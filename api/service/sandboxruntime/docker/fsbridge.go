package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// errPathEscapesWorkspace 表示请求路径解析后落在会话工作区之外
var errPathEscapesWorkspace = errors.New("path escapes sandbox workspace")

type FsBridge struct {
	hostRoot         string
	containerWorkdir string
}

func NewFsBridge(hostRoot, containerWorkdir string) *FsBridge {
	if strings.TrimSpace(hostRoot) == "" {
		hostRoot = filepath.Join(os.TempDir(), "53ai-sandbox")
	}
	if strings.TrimSpace(containerWorkdir) == "" {
		containerWorkdir = "/workspace"
	}
	return &FsBridge{hostRoot: hostRoot, containerWorkdir: containerWorkdir}
}

// relativePath 把容器路径归一化为工作区相对路径，拒绝 ../ 形式的越界
func (b *FsBridge) relativePath(path string) (string, error) {
	path = strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	path = strings.TrimPrefix(path, "./")
	if path == "" || path == "." {
		return ".", nil
	}

	containerRoot := filepath.ToSlash(filepath.Clean(b.containerWorkdir))
	if strings.HasPrefix(path, "/") {
		cleaned := filepath.ToSlash(filepath.Clean(path))
		if cleaned != containerRoot && !strings.HasPrefix(cleaned, containerRoot+"/") {
			return ".", nil
		}
		path = strings.TrimPrefix(strings.TrimPrefix(cleaned, containerRoot), "/")
	}

	rel := filepath.ToSlash(filepath.Clean(path))
	if rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return "", errPathEscapesWorkspace
	}
	if rel == "." {
		return ".", nil
	}
	return rel, nil
}

// resolveHostPath 把容器路径映射为宿主路径：逐段解析软链并校验结果始终位于工作区内。
// 指向工作区之外的软链（含中间目录、悬空软链）都会被拒绝，写新文件时只校验已存在的父路径。
func (b *FsBridge) resolveHostPath(path string) (string, error) {
	rel, err := b.relativePath(path)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(b.hostRoot)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return root, nil
	}

	current := root
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		next := filepath.Join(current, part)
		info, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				// 剩余组件尚不存在，不可能已是软链，直接拼接（后续由 MkdirAll 创建）
				return filepath.Join(append([]string{next}, parts[i+1:]...)...), nil
			}
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			current = next
			continue
		}
		resolved, err := resolveSymlink(next)
		if err != nil {
			return "", err
		}
		if !withinRoot(root, resolved) {
			return "", errPathEscapesWorkspace
		}
		current = resolved
	}
	return current, nil
}

// resolveSymlink 沿软链链解析到最终目标；目标不存在时返回其字面路径，由调用方做包含性校验
func resolveSymlink(link string) (string, error) {
	target := link
	for depth := 0; depth < 40; depth++ {
		info, err := os.Lstat(target)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return target, nil
			}
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return target, nil
		}
		next, err := os.Readlink(target)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(target), next)
		}
		target = filepath.Clean(next)
	}
	return "", fmt.Errorf("too many levels of symbolic links: %s", link)
}

func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (b *FsBridge) resolveContainerPath(path string) string {
	containerRoot := filepath.Clean(b.containerWorkdir)
	if strings.TrimSpace(path) == "" || path == "." {
		return containerRoot
	}
	path = strings.ReplaceAll(path, "\\", "/")
	path = strings.TrimPrefix(path, "./")
	if strings.HasPrefix(path, "/") {
		cleaned := filepath.Clean(path)
		if cleaned == containerRoot || strings.HasPrefix(cleaned, containerRoot+"/") {
			return cleaned
		}
		return containerRoot
	}
	return filepath.Clean(filepath.Join(containerRoot, path))
}

func (b *FsBridge) ReadFile(ctx context.Context, path string) (string, error) {
	cleaned, err := b.resolveHostPath(path)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(cleaned, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (b *FsBridge) WriteFile(ctx context.Context, path, content string, appendMode bool) error {
	cleaned, err := b.resolveHostPath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cleaned), 0755); err != nil {
		return err
	}
	flag := os.O_CREATE | os.O_WRONLY | openNoFollow
	if appendMode {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(cleaned, flag, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(content)
	return err
}

func (b *FsBridge) ListDir(ctx context.Context, path string) ([]string, error) {
	cleaned, err := b.resolveHostPath(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(cleaned)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		out = append(out, filepath.ToSlash(filepath.Join(cleaned, entry.Name())))
	}
	return out, nil
}

func (b *FsBridge) Stat(ctx context.Context, path string) (os.FileInfo, error) {
	cleaned, err := b.resolveHostPath(path)
	if err != nil {
		return nil, err
	}
	return os.Stat(cleaned)
}

func (b *FsBridge) ContainerPath(path string) string {
	return b.resolveContainerPath(path)
}
