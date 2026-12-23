package relay

import (
	"fmt"
	"strings"
	"sync"

	"github.com/53AI/53AIHub/service/rag"
	"github.com/gin-gonic/gin"
)

const requestSourceRegistryGinKey = "rag_request_source_registry"

// RequestSourceRegistry 是请求级并发安全的来源引用注册表。
// 在多轮 Agentic 检索或 Batch Map-Reduce 分治检索中，保证跨轮次/跨批次的
// [Source:docIdx-chunkIdx] 全局唯一、去重且单调递增，并与 SaveRAGStats 无缝对接。
type RequestSourceRegistry struct {
	mu                sync.Mutex
	sources           []rag.SourceReference
	docOrdinalByKey   map[string]int
	chunkOrdinalByDoc map[int]int
	itemIndexByKey    map[string]int
	refIndexByID      map[string]int
}

func NewRequestSourceRegistry() *RequestSourceRegistry {
	return &RequestSourceRegistry{
		docOrdinalByKey:   make(map[string]int),
		chunkOrdinalByDoc: make(map[int]int),
		itemIndexByKey:    make(map[string]int),
		refIndexByID:      make(map[string]int),
	}
}

func getOrCreateRequestSourceRegistry(c *gin.Context) *RequestSourceRegistry {
	if c != nil {
		if existing, ok := c.Get(requestSourceRegistryGinKey); ok {
			if reg, ok := existing.(*RequestSourceRegistry); ok && reg != nil {
				return reg
			}
		}
	}
	reg := NewRequestSourceRegistry()
	if c != nil {
		c.Set(requestSourceRegistryGinKey, reg)
	}
	return reg
}

func registryDocKey(s rag.SourceReference) string {
	switch strings.ToLower(strings.TrimSpace(s.SourceType)) {
	case "wiki":
		if s.WikiPageID > 0 {
			return fmt.Sprintf("wiki:%d", s.WikiPageID)
		}
		if s.Title != "" {
			return "wiki_title:" + s.Title
		}
	case "web":
		if s.URL != "" {
			return "web:" + s.URL
		}
	case "graph":
		return fmt.Sprintf("graph:%d", s.ChunkID)
	}
	if s.FileID > 0 {
		return fmt.Sprintf("file:%d", s.FileID)
	}
	if s.FileName != "" {
		return "filename:" + s.FileName
	}
	return fmt.Sprintf("anon:%d", s.ChunkID)
}

func registryItemKey(s rag.SourceReference) string {
	docKey := registryDocKey(s)
	if s.ChunkID > 0 {
		return fmt.Sprintf("%s|chunk:%d", docKey, s.ChunkID)
	}
	if s.WikiPageID > 0 && s.Title != "" {
		return fmt.Sprintf("%s|title:%s", docKey, s.Title)
	}
	contentKey := strings.TrimSpace(s.Content)
	if len(contentKey) > 120 {
		contentKey = contentKey[:120]
	}
	return fmt.Sprintf("%s|text:%s", docKey, contentKey)
}

// Register 注册一批来源并返回带全局唯一 ReferenceID 与 SourceKey 的规范副本。
// 重复切片会复用首次分配的 ReferenceID（若新分更高则刷新分数）。
func (r *RequestSourceRegistry) Register(incoming []rag.SourceReference) []rag.SourceReference {
	if r == nil || len(incoming) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	registered := make([]rag.SourceReference, 0, len(incoming))
	for _, item := range incoming {
		itemKey := registryItemKey(item)
		if idx, exists := r.itemIndexByKey[itemKey]; exists {
			existing := &r.sources[idx]
			if item.Score > existing.Score {
				existing.Score = item.Score
			}
			if existing.Content == "" && item.Content != "" {
				existing.Content = item.Content
			}
			registered = append(registered, *existing)
			continue
		}

		docKey := registryDocKey(item)
		docOrd, ok := r.docOrdinalByKey[docKey]
		if !ok {
			docOrd = len(r.docOrdinalByKey) + 1
			r.docOrdinalByKey[docKey] = docOrd
		}
		chunkOrd := r.chunkOrdinalByDoc[docOrd] + 1
		r.chunkOrdinalByDoc[docOrd] = chunkOrd

		refID := fmt.Sprintf("%d-%d", docOrd, chunkOrd)
		item.ReferenceID = refID
		item.SourceKey = fmt.Sprintf("[Source:%s]", refID)

		idx := len(r.sources)
		r.sources = append(r.sources, item)
		r.itemIndexByKey[itemKey] = idx
		r.refIndexByID[refID] = idx
		registered = append(registered, item)
	}
	return registered
}

// ResolveReferenceID 按 ReferenceID（如 "1-2" 或 "[Source:1-2]"）反查已注册来源。
func (r *RequestSourceRegistry) ResolveReferenceID(refID string) (rag.SourceReference, bool) {
	if r == nil {
		return rag.SourceReference{}, false
	}
	cleaned := strings.TrimSpace(refID)
	cleaned = strings.TrimPrefix(cleaned, "[Source:")
	cleaned = strings.TrimPrefix(cleaned, "Source:")
	cleaned = strings.TrimSuffix(cleaned, "]")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return rag.SourceReference{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx, ok := r.refIndexByID[cleaned]
	if !ok || idx < 0 || idx >= len(r.sources) {
		return rag.SourceReference{}, false
	}
	return r.sources[idx], true
}

// Snapshot 返回全部已注册来源的拷贝。
func (r *RequestSourceRegistry) Snapshot() []rag.SourceReference {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]rag.SourceReference, len(r.sources))
	copy(out, r.sources)
	return out
}

// Count 返回当前已注册的去重来源数量。
func (r *RequestSourceRegistry) Count() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sources)
}

// SyncToGin 将注册表最新快照同步到 Gin Context 的 rag_sources，供 SaveRAGStats 落库与防幻觉引用校验。
func (r *RequestSourceRegistry) SyncToGin(c *gin.Context) {
	if r == nil || c == nil {
		return
	}
	c.Set("rag_sources", r.Snapshot())
}
