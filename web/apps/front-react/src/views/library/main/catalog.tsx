import {
  useState,
  useRef,
  useCallback,
  forwardRef,
  useImperativeHandle,
  useMemo,
  useEffect,
} from "react";
import { Tree, Modal, Input, Tooltip, message } from "antd";
import { Dropdown, SafeImage } from "@km/shared-components-react";
import type { TreeProps, TreeDataNode } from "antd";
import { SvgIcon } from "@km/shared-components-react";
import { useNavigate, useParams } from "react-router-dom";
import { useLibraryStore } from "@/stores/modules/library";
import { CatalogDropdown } from "./components/catalog/dropdown";
import LibraryPermission from "../components/permission/Library";
import FilePermission from "../components/permission/File";
import {
  PERMISSION_TYPE,
  type PermissionType,
} from "@/components/KMPermission/constant";
import { checkKMPermission } from "@/utils/km-permission";
import { buildUrl } from "@/utils/router";
import { t } from "@/locales";
import { filesApi } from "@/api/modules/files";
import { generateUniqueName } from "@/utils/uniqueName";
import { stripFileExt, withMarkdownSuffix } from "@/utils/fileExt";
import {
  MoveToModal,
  type MoveToModalSource,
} from "@/views/mine/components/MoveToModal";
import type { FetchDirsFn } from "@/views/mine/hooks/useFolderTree";
import "./catalog.css";

/** 重命名错误提示 — 区分文件/文件夹 */
function getRenameErrorMessage(e: any, isFile: boolean): string {
  const msg = e?.response?.data?.message || e?.message || "";
  if (msg.includes("目标路径已存在")) {
    return `${isFile ? "文件" : "文件夹"}名已存在`;
  }
  return msg || "重命名失败";
}

interface FileItem {
  id: string;
  name: string;
  path: string;
  library_id: string;
  isfile: boolean;
  isfolder: boolean;
  icon?: string;
  permission: number;
  base_path?: string;
  file_ext?: string;
  children?: FileItem[];
  [key: string]: any;
}

interface CatalogProps {
  onUpload?: (type: "file" | "folder", basePath: string) => void;
  className?: string;
}

export interface CatalogRef {
  renameFile: (data: FileItem) => void;
  createFolder: (path: string) => void;
  createMd: (path: string) => void;
  deleteFile: (data: FileItem) => Promise<void>;
  editFile: (data: FileItem) => void;
  router: (data: FileItem, query?: Record<string, any>) => void;
  newTab: (data: FileItem) => Window | null;
  filter: (keyword: string) => void;
  command: (cmd: string, data: FileItem) => void;
  // 打开内置「移动到」弹窗。复用 catalog 内的 MoveToModal/fetchDirs/确认逻辑，
  // 外部调用方（如 file header 的 FileMore）只需传入目标 FileItem 即可。
  moveTo: (data: FileItem) => void;
  // 展开并滚动定位到指定节点（与首次进入一致）。供外部如 FileSearch 选中后调用。
  scrollToNode: (nodeId: string) => void;
}

export const Catalog = forwardRef<CatalogRef, CatalogProps>(
  ({ onUpload, className }, ref) => {
    const navigate = useNavigate();
    const params = useParams<{ id: string; fid: string }>();

    // Slice selectors — 仅在订阅字段变化时触发组件重渲染，
    // 避免之前 useLibraryStore() 整库订阅导致树在 sidebar/assistant 等无关更新时连带重建。
    const files = useLibraryStore((s) => s.files);
    const currentFileId = useLibraryStore((s) => s.currentFileId);
    const currentFileDetail = useLibraryStore((s) => s.currentFileDetail);
    const expandedKeys = useLibraryStore((s) => s.expandedKeys);
    const fileViewType = useLibraryStore((s) => s.fileViewType);
    const treeFilesFn = useLibraryStore((s) => s.treeFiles);
    const setExpandedKeys = useLibraryStore((s) => s.setExpandedKeys);
    const findNodeInPath = useLibraryStore((s) => s.findNodeInPath);
    const findNodeInBasePath = useLibraryStore((s) => s.findNodeInBasePath);
    const loadFilesAll = useLibraryStore((s) => s.loadFilesAll);
    const loadDir = useLibraryStore((s) => s.loadDir);

    // 悬停预取：鼠标停在目录节点上 150ms 就提前拉该层子项，展开时直接命中缓存
    const hoverPrefetchTimer = useRef<number | null>(null);
    const prefetchOnHover = useCallback(
      (file: FileItem) => {
        if (!file.isfolder) return;
        if (hoverPrefetchTimer.current) {
          window.clearTimeout(hoverPrefetchTimer.current);
        }
        hoverPrefetchTimer.current = window.setTimeout(() => {
          void loadDir(file.path);
        }, 150);
      },
      [loadDir],
    );
    const cancelHoverPrefetch = useCallback(() => {
      if (hoverPrefetchTimer.current) {
        window.clearTimeout(hoverPrefetchTimer.current);
        hoverPrefetchTimer.current = null;
      }
    }, []);
    const renameFileAction = useLibraryStore((s) => s.rename);
    const deleteFileAction = useLibraryStore((s) => s.deleteFile);
    const createFolderAction = useLibraryStore((s) => s.createFolder);
    const createFileAction = useLibraryStore((s) => s.createFile);
    // 当前知识库名称，作为「移动到」弹窗的根标签文案展示。
    // store.library 在路由进入后由 loadLibrary() 异步填充，未就绪时降级为空串，
    // 弹窗内部 title 用 {title && ...} 守卫，name 为空时不渲染该段。
    const libraryName = useLibraryStore((s) => s.library?.name || "");

    // 缓存 treeFiles —— 仅在 files 变化时重建，避免每次渲染都重跑 buildFileTree
    // biome-ignore lint/correctness/useExhaustiveDependencies: treeFilesFn 是稳定 slice 选择器但其内部通过 get() 读取最新 files；列出 files 才能在 files 变化时刷新缓存，否则 memo 会永远返回初次结果。
    const treeFiles = useMemo(() => treeFilesFn(), [treeFilesFn, files]);
    const treeRef = useRef<any>(null);
    const treeContainerRef = useRef<HTMLDivElement>(null);
    const dragExpandTimerRef = useRef<number>(0);
    // 当前拖拽悬停的文件夹 ID。
    // 用 ref 同步读用于 handleDrop 决策；用 rAF 节流后的 state 触发 buildTreeData 重建，
    // 避免每个 mouseMove 都重渲整棵树（一次拖拽有数百次 mousemove）。
    const dragOverFolderIdRef = useRef<string | null>(null);
    const dragOverRafRef = useRef<number | null>(null);
    const [dragOverFolderId, setDragOverFolderIdState] = useState<string | null>(
      null,
    );
    const setDragOverFolderId = useCallback((id: string | null) => {
      if (dragOverFolderIdRef.current === id) return;
      dragOverFolderIdRef.current = id;
      if (dragOverRafRef.current != null) return;
      dragOverRafRef.current = requestAnimationFrame(() => {
        dragOverRafRef.current = null;
        setDragOverFolderIdState(dragOverFolderIdRef.current);
      });
    }, []);
    const clearDragOverFolderId = useCallback(() => {
      dragOverFolderIdRef.current = null;
      if (dragOverRafRef.current != null) {
        cancelAnimationFrame(dragOverRafRef.current);
        dragOverRafRef.current = null;
      }
      setDragOverFolderIdState(null);
    }, []);
    const [treeHeight, setTreeHeight] = useState<number>(400);
    const [, setSearchValue] = useState("");
    const [renameModalVisible, setRenameModalVisible] = useState(false);
    const [renameValue, setRenameValue] = useState("");
    const [renamingFile, setRenamingFile] = useState<FileItem | null>(null);

    // 「移动到」弹窗状态
    const [moveToModalVisible, setMoveToModalVisible] = useState(false);
    const [moveToSourceItem, setMoveToSourceItem] =
      useState<MoveToModalSource | null>(null);

    // Inline editing state
    const [editingNodeId, setEditingNodeId] = useState<string | null>(null);
    const [editingNodeValue, setEditingNodeValue] = useState("");
    const inlineInputRef = useRef<HTMLInputElement>(null);

    const libraryId = params.id || "";

    // Update tree height when container resizes
    useEffect(() => {
      const container = treeContainerRef.current;
      if (!container) return;

      const resizeObserver = new ResizeObserver((entries) => {
        for (const entry of entries) {
          setTreeHeight(entry.contentRect.height);
        }
      });

      resizeObserver.observe(container);
      return () => resizeObserver.disconnect();
    }, []);

    // 收集目标节点在嵌套树中的祖先文件夹 id（按 root -> ... -> parent 顺序）
    // 文件夹路径索引：在 files 变化时一次性建表，让祖先查询从 O(n) 降到 O(depth)
    const folderPathIndex = useMemo(() => {
      const pathToId = new Map<string, string>();
      const idToBasePath = new Map<string, string>();
      for (const f of files) {
        if (!f.isfile) {
          pathToId.set(f.path, f.id);
          idToBasePath.set(f.id, f.base_path || "");
        }
      }
      return { pathToId, idToBasePath };
    }, [files]);

    // 深链接目标：URL 上的节点 id。必须响应式取——Catalog 常驻在 /library/:id 下，
    // 从对话/搜索跳到另一个文件的深链接时组件不会重挂，挂载时取一次会拿到过期值。
    const deepLinkNodeId = params.fid ?? null;
    // 已定位过的目标文件 id：同一目标只展开滚动一次，换目标时重新定位
    const locatedFileIdRef = useRef<string | null>(null);
    // 懒加载深链接：补齐祖先目录链只做一次，避免逐级加载期间 effect 反复触发
    const ancestorLoadingRef = useRef(false);
    // 祖先链补齐的轮次计数（最多 3 轮）。作为 effect 依赖，让补齐/失败后仍有重新定位的机会，
    // 否则 ref 与依赖都不变，effect 不会复跑，目录树会永久停在"未定位"。
    const [ancestorRetry, setAncestorRetry] = useState(0);
    const scrollGenerationRef = useRef(0);

    // 展开 target 的祖先目录，并在下一帧 DOM 提交后滚动定位到该节点（最多重试 5 帧）。
    // 首次进入与 FileSearch 选中后共用同一套“展开+滚动”逻辑。
    const scrollTreeToTarget = useCallback(
      (nodeId: string) => {
        const target = files.find((f) => f.id === nodeId);
        if (!target) return;
        const { pathToId, idToBasePath } = folderPathIndex;
        let parentPath = target.base_path ?? "";
        const ancestors: string[] = [];
        let hops = 0;
        while (parentPath && hops < 512) {
          const fid = pathToId.get(parentPath);
          if (!fid) break;
          ancestors.push(fid);
          parentPath = idToBasePath.get(fid) ?? "";
          hops++;
        }
        const missing = ancestors.filter((id) => !expandedKeys.includes(id));
        if (missing.length) setExpandedKeys([...expandedKeys, ...missing]);

        // 下一帧 DOM 提交后滚动到目标（最多重试 5 帧）
        const generation = ++scrollGenerationRef.current;
        const tryScroll = (t = 1) => {
          if (scrollGenerationRef.current !== generation) return;
          try {
            treeRef.current?.scrollTo?.({ key: nodeId, align: "auto" });
          } catch {
            if (t < 5) requestAnimationFrame(() => tryScroll(t + 1));
            else console.warn(`[catalog] scrollTo 未命中 key=${nodeId}`);
          }
        };
        requestAnimationFrame(() => tryScroll());
      },
      [files, folderPathIndex, expandedKeys, setExpandedKeys],
    );

    useEffect(() => {
      // 只对 URL 指定的节点做定位；页面内其它切换交给显式 scrollToNode
      if (!deepLinkNodeId || !currentFileId || currentFileId !== deepLinkNodeId) return;
      // 同一目标只定位一次；换目标时允许重新定位
      if (locatedFileIdRef.current === currentFileId) return;
      const target = files?.find((f) => f.id === currentFileId);
      if (target) {
        locatedFileIdRef.current = currentFileId;
        ancestorLoadingRef.current = false;
        scrollTreeToTarget(currentFileId);
        return;
      }
      // 懒加载深链接：目标不在 files 里，按详情 path 逐级补齐祖先目录链。
      // 补齐后 files 变化会再触发本 effect 完成定位；仍缺席则靠 ancestorRetry 再补，
      // 最多 3 轮，避免后端异常时无限请求。
      if (ancestorLoadingRef.current || ancestorRetry >= 3) return;
      const fullPath = currentFileDetail?.path;
      if (!fullPath) return;
      const dirs = fullPath.split("/").filter(Boolean).slice(0, -1);
      if (dirs.length === 0) return;
      ancestorLoadingRef.current = true;
      // 与 store.loadDir 的约定一致，一律传带前导斜杠的绝对路径
      let chain: Promise<void> = Promise.resolve();
      for (let i = 1; i <= dirs.length; i++) {
        const dirPath = `/${dirs.slice(0, i).join("/")}`;
        chain = chain.then(() => loadDir(dirPath));
      }
      chain
        .catch(() => undefined)
        .then(() => {
          ancestorLoadingRef.current = false;
          setAncestorRetry((round) => round + 1);
        });
    }, [currentFileId, currentFileDetail, ancestorRetry, files, deepLinkNodeId, loadDir, scrollTreeToTarget]);

    // 卸载时清理挂起的 rAF（拖拽悬停）
    useEffect(() => {
      return () => {
        // 滚动 rAF 无需显式取消：scrollGenerationRef 已让过期回调 no-op
        if (dragOverRafRef.current != null) {
          cancelAnimationFrame(dragOverRafRef.current);
          dragOverRafRef.current = null;
        }
      };
    }, []);

    // Start inline editing
    const startInlineEdit = useCallback(
      (nodeId: string, currentName: string) => {
        setEditingNodeId(nodeId);
        setEditingNodeValue(currentName);
      },
      [],
    );

    // Stop inline editing
    const stopInlineEdit = useCallback(() => {
      setEditingNodeId(null);
      setEditingNodeValue("");
    }, []);

    // Handle inline edit save
    const handleInlineEditSave = useCallback(
      async (data: FileItem, newName: string) => {
        // 过滤掉 / 字符
        const sanitized = newName.replace(/\//g, "");
        const fullName = data.isfile
          ? withMarkdownSuffix(sanitized, data.file_ext)
          : sanitized;

        // 显示名没变化时不发起重命名（扩展名大小写差异不算变化）
        const unchanged = data.isfile
          ? stripFileExt(data.name, data.file_ext) === sanitized
          : data.name === sanitized;
        if (unchanged) {
          stopInlineEdit();
          return;
        }

        // Check for duplicate names：在归一化的显示名空间里做去重
        const siblings = findNodeInBasePath(data.base_path, treeFiles);
        const isDuplicate = siblings.some(
          (item) => item.id !== data.id && item.name === fullName,
        );

        let finalName = fullName;
        if (isDuplicate) {
          // baseName = 去除 realExt 后的显示名（与 existingNames 空间一致）
          const baseName = data.isfile
            ? stripFileExt(newName, data.file_ext)
            : newName;
          const existingDisplayNames = siblings
            .filter((item) => item.id !== data.id)
            .map((item) =>
              data.isfile ? stripFileExt(item.name, data.file_ext) : item.name,
            );
          const uniqueBase = generateUniqueName(baseName, existingDisplayNames);
          finalName = data.isfile
            ? withMarkdownSuffix(uniqueBase, data.file_ext)
            : uniqueBase;
        }

        const finalPath = `${data.base_path}/${finalName}`;
        try {
          await renameFileAction(data.id, finalPath);
          loadFilesAll();
          stopInlineEdit();
        } catch (e: any) {
          message.error(getRenameErrorMessage(e, data.isfile));
          // 关闭内联编辑模式，tree 节点会从 store 中读取原始名称
          stopInlineEdit();
        }
      },
      [
        renameFileAction,
        loadFilesAll,
        findNodeInBasePath,
        stopInlineEdit,
        treeFiles,
      ],
    );

    // Navigate to file/folder
    const fileRouteNavigate = useCallback(
      (data: FileItem, view?: string, query?: Record<string, any>) => {
        const routeName = data.isfile
          ? view === "edit"
            ? `/library/${libraryId}/file/${data.id}/chunks-edit`
            : view === "chunks"
              ? `/library/${libraryId}/file/${data.id}/chunks`
              : `/library/${libraryId}/file/${data.id}`
          : `/library/${libraryId}/folder/${data.id}`;

        navigate(
          routeName +
            (query ? `?${new URLSearchParams(query).toString()}` : ""),
        );
      },
      [navigate, libraryId],
    );

    const handleEditFile = useCallback(
      (data: FileItem) => {
        fileRouteNavigate(data, "edit");
      },
      [fileRouteNavigate],
    );

    const handleView = useCallback(
      (data: FileItem, query?: Record<string, any>) => {
        const view =
          fileViewType === "chunk" ? "chunks" : undefined;
        fileRouteNavigate(data, view, query);
      },
      [fileRouteNavigate, fileViewType],
    );

    // Refresh parent node
    // 用 getState() 读最新 expandedKeys，避免 deps 含 expandedKeys 击穿下游 useMemo 链。
    const refreshParentNode = useCallback(
      (path: string) => {
        const { expandedKeys: currentKeys, setExpandedKeys: setKeys } =
          useLibraryStore.getState();
        const currentExpandedKeys = [...currentKeys];
        loadFilesAll().then(() => {
          setKeys(currentExpandedKeys);
        });
      },
      [loadFilesAll],
    );

    // 新建子项后把父文件夹追加进展开列表（幂等），保证未展开的父目录里新子项可见；父为根目录时返回原数组
    const expandParent = (
      parentFolder: FileItem | null,
      currentExpandedKeys: string[],
    ): string[] => {
      if (!parentFolder?.isfolder || currentExpandedKeys.includes(parentFolder.id)) {
        return currentExpandedKeys;
      }
      return [...currentExpandedKeys, parentFolder.id];
    };

    // Create folder with unique name
    const createFolder = useCallback(
      (path: string) => {
        const nodes = findNodeInBasePath(path, treeFiles);
        const existingNames = nodes.map((item) => item.name);
        const name = generateUniqueName("无标题文件夹", existingNames);
        const parentFolder = findNodeInPath(path, treeFiles);
        createFolderAction({ name, path }).then((res: any) => {
          // Save current expanded state via getState() 读最新值
          const { expandedKeys: currentKeys, setExpandedKeys: setKeys } =
            useLibraryStore.getState();
          const currentExpandedKeys = [...currentKeys];
          loadFilesAll().then(() => {
            // Restore expanded state
            setKeys(expandParent(parentFolder, currentExpandedKeys));
            // 根目录新建时，若当前滚动停留在别处（如底部选中了文件），树不会自动回到顶部，
            // 新项目可能在视口外 —— 延迟到节点渲染后滚动定位（与内联编辑同一时机）
            if (!path) {
              setTimeout(() => {
                treeRef.current?.scrollTo?.({ key: res.id, align: "auto" });
              }, 100);
            }
            // Start inline editing for the new folder
            setTimeout(() => {
              startInlineEdit(res.id, name);
            }, 100);
          });
        });
      },
      [
        createFolderAction,
        findNodeInBasePath,
        findNodeInPath,
        loadFilesAll,
        startInlineEdit,
        treeFiles,
      ],
    );

    // Create MD file with unique name
    const createMd = useCallback(
      (path: string) => {
        const nodes = findNodeInBasePath(path, treeFiles);
        // 在归一化的显示名空间（无 .md）里做去重
        const existingNames = nodes.map((item) => item.name.replace(".md", ""));
        const baseName = generateUniqueName("无标题知识", existingNames);
        const name = `${baseName}.md`;
        const parentFolder = findNodeInPath(path, treeFiles);
        createFileAction({ name, path, permissions: [] })
          .then((res: any) => {
            // Save current expanded state via getState() 读最新值
            const { expandedKeys: currentKeys, setExpandedKeys: setKeys } =
              useLibraryStore.getState();
            const currentExpandedKeys = [...currentKeys];
            loadFilesAll().then(() => {
              // Restore expanded state
              setKeys(expandParent(parentFolder, currentExpandedKeys));
              // 根目录新建时，若当前滚动停留在别处（如底部选中了文件），树不会自动回到顶部，
              // 新项目可能在视口外 —— 延迟到节点渲染后滚动定位（与内联编辑同一时机）
              if (!path) {
                setTimeout(() => {
                  treeRef.current?.scrollTo?.({ key: res.id, align: "auto" });
                }, 100);
              }
              // Start inline editing for the new file
              setTimeout(() => {
                startInlineEdit(res.id, baseName);
              }, 100);
            });
          });
      },
      [
        createFileAction,
        findNodeInBasePath,
        findNodeInPath,
        loadFilesAll,
        startInlineEdit,
        treeFiles,
      ],
    );

    // Rename file/folder - open modal
    const openRenameModal = useCallback((data: FileItem) => {
      const currentName = data.isfile
        ? stripFileExt(data.name, data.file_ext)
        : data.name;
      setRenamingFile(data);
      setRenameValue(currentName);
      setRenameModalVisible(true);
    }, []);

    // Handle rename confirmation
    const handleRenameConfirm = useCallback(() => {
      if (!renamingFile || !renameValue.trim()) return;

      // 过滤掉 / 字符
      const sanitized = renameValue.replace(/\//g, "");
      const fullName = renamingFile.isfile
        ? withMarkdownSuffix(sanitized, renamingFile.file_ext)
        : sanitized;
      const newPath = `${renamingFile.base_path}/${fullName}`;

      const unchanged = renamingFile.isfile
        ? stripFileExt(renamingFile.name, renamingFile.file_ext) === sanitized
        : renamingFile.name === sanitized;
      if (unchanged) {
        setRenameModalVisible(false);
        return;
      }

      if (renamingFile.path === newPath) {
        setRenameModalVisible(false);
        return;
      }

      renameFileAction(renamingFile.id, newPath)
        .then(() => {
          loadFilesAll();
          setRenameModalVisible(false);
        })
        .catch((e: any) => {
          message.error(getRenameErrorMessage(e, renamingFile.isfile));
        });
    }, [renamingFile, renameValue, renameFileAction, loadFilesAll]);

    // Delete file/folder
    const deleteFile = useCallback(
      async (data: FileItem) => {
        const confirmMessage = data.isfolder
          ? t("status.files_del")
          : t("status.file_del");

        Modal.confirm({
          title: t("common.tip"),
          content: confirmMessage,
          okText: t("action.confirm"),
          cancelText: t("action.cancel"),
          onOk: async () => {
            await deleteFileAction(data);
            if (currentFileId === data.id) {
              // Check if there's a parent folder
              if (data.base_path) {
                // Find parent folder
                const parentFolder = findNodeInPath(
                  data.base_path,
                  treeFiles,
                );
                if (parentFolder) {
                  // Navigate to parent folder page
                  navigate({
                    pathname: `/library/${libraryId}/folder/${parentFolder.id}`,
                  });
                  return;
                }
              }
              // No parent folder, navigate to home
              navigate(`/library/${libraryId}`);
            }
          },
        });
      },
      [
        deleteFileAction,
        currentFileId,
        treeFiles,
        findNodeInPath,
        navigate,
        libraryId,
      ],
    );

    // 「移动到」弹窗适配：基于 filesApi.all 按 parent_path 列目录内/文件内子项。
    // - 路径参数：MoveToModal 用 '/' 表示根目录、'/A' 表示 A 文件夹内。
    //   /api/files/all 的语义：parent_path 为空 = 递归返回整库；'/' = 仅根级直接子项；
    //   '/A' = 仅 A 内直接子项。根级必须显式传 '/'（与 Space/dialog 的 loadFilesAll(id, '/')
    //   一致）。此前根级漏传 parent_path，弹窗一打开就把整库节点拉回并平铺成根级树节点
    //   （弹窗 Tree 未开虚拟滚动），大库直接卡死页面。
    // - type 参数：MoveToModal 内部传 'dir' / 'file'，直接透传给后端按类型过滤，
    //   避免每次懒加载把 dir+file 全量拉回再前端过滤；返回的 RawFileItem.type 是
    //   0/1，仍按 targetType 兜底过滤。
    // - 权限校验：filesApi.all 每条记录已随接口下发 permission（当前用户最高权限），
    //   权限 < edit_knowledge 的项标记 disabled（tooltip 由 MoveToModal 渲染），
    //   这样用户无法把文件搬到自己没有写权限的目录下。
    // 关键词搜索暂未在 library 维度实现，遇到 keyword 时返回空（保持弹窗可用）。
    // 根目录自身（path === '/'）的过滤由 MoveToModal 内部 filteredFetchDirs 完成，
    // 任何调用方都自带防御，不依赖外部记得过滤。
    const moveToFetchDirs = useMemo<FetchDirsFn>(
      () => async (params) => {
        if (params.keyword) {
          return { data: [] }
        }
        const targetType = params.type === 'file' ? 1 : 0
        // 根级显式传 '/'：空 parent_path 会被后端理解为「递归返回整库」
        const parentPath = !params.path || params.path === '/' ? '/' : params.path
        const apiParams: {
          library_id: string
          parent_path: string
          type?: string
        } = {
          library_id: libraryId,
          parent_path: parentPath,
          type: params.type,
        }
        const list = await filesApi.all({ ...apiParams, fields: 'light' })
        const filtered = (list || []).filter(
          (item: any) => item.type === targetType,
        )

        const noPermissionReason =
          t("move_to.no_permission") || "当前用户没有操作权限"
        const data = filtered.map((item: any) => {
          // 文件：优先用 upload_file.file_name（如 myFile.pdf），
          //         避免双重扩展名 .pdf.md 在 UI 上展示为 .pdf.md；
          // 文件夹：path 最后一段。
          const segment =
            item.path?.split('/').filter(Boolean).pop() || item.path
          const isFolder = item.type === 0
          const name = isFolder
            ? segment
            : item.upload_file?.file_name || segment
          const maxPerm =
            typeof item.permission === "number"
              ? item.permission
              : PERMISSION_TYPE.none
          // 文件夹：无 edit_knowledge 权限视为不可作为目标（即便能看到）。
          // 文件行始终 disabled（MoveToModal 内已默认），这里仍写入 reason 用于 tooltip 文案。
          const disabled =
            !isFolder ||
            maxPerm < PERMISSION_TYPE.edit_knowledge
          return {
            id: String(item.id),
            name,
            path: item.path,
            disabled,
            disabledReason: disabled ? noPermissionReason : undefined,
          }
        })
        return { data }
      },
      [libraryId],
    )

    // 打开「移动到」弹窗
    const openMoveToModal = useCallback((data: FileItem) => {
      setMoveToSourceItem({
        id: data.id,
        name: data.name,
        path: data.path,
        isfolder: data.isfolder,
        file_ext: data.file_ext,
        icon: data.icon,
      })
      setMoveToModalVisible(true)
    }, [])

    // 提交移动：调 filesApi.rename 改 path 实现移动，刷新文件树
    const handleMoveToConfirm = useCallback(
      async (targetPath: string) => {
        if (!moveToSourceItem) return
        try {
          // 与现有 handleDrop 一致：catalog 内的文件最终都带 .md 后缀，
          // FileItem.name 已剥离 .md，需按 file_ext 重新拼回扩展名。
          const ext = moveToSourceItem.file_ext || ''
          const isMd = ext === 'md'
          const realExt = isMd ? '' : ext ? `.${ext.replace(/^\./, '')}` : ''
          const fileName = moveToSourceItem.isfolder
            ? moveToSourceItem.name
            : `${moveToSourceItem.name}${realExt}${isMd ? '.md' : ''}`
          const normalizedTarget =
            targetPath === '/' ? '' : targetPath.replace(/\/$/, '')
          const newPath = `${normalizedTarget}/${fileName}`

          await renameFileAction(moveToSourceItem.id, newPath)
          loadFilesAll()
          message.success(t("mine.moved"))
          setMoveToModalVisible(false)
          setMoveToSourceItem(null)
        } catch (error: any) {
          message.error(
            error?.response?.data?.message ||
              error?.message ||
              t("mine.move_failed"),
          )
        }
      },
      [moveToSourceItem, renameFileAction, loadFilesAll],
    )

    // Handle command from dropdown
    const handleCommand = useCallback(
      (command: string) => {
        switch (command) {
          case "create_md":
            createMd("");
            break;
          case "create_folder":
            createFolder("");
            break;
          case "upload_file":
            onUpload?.("file", "");
            break;
          case "upload_folder":
            onUpload?.("folder", "");
            break;
        }
        document.body.click();
      },
      [createMd, createFolder, onUpload],
    );

    // Handle tree node command
    const handleTreeCommand = useCallback(
      (command: string, data: FileItem) => {
        switch (command) {
          case "rename":
            openRenameModal(data);
            break;
          case "move-to":
            openMoveToModal(data);
            break;
          case "delete":
            deleteFile(data);
            break;
        }
      },
      [openRenameModal, openMoveToModal, deleteFile],
    );

    // Handle folder command
    // 用 getState() 读最新 expandedKeys，避免 deps 含 expandedKeys 击穿下游 useMemo 链。
    const handleFolderCommand = useCallback(
      (command: string, data: FileItem) => {
        // Auto-expand the folder if it's not already expanded
        const { expandedKeys: currentKeys, setExpandedKeys: setKeys } =
          useLibraryStore.getState();
        if (data.isfolder && !currentKeys.includes(data.id)) {
          setKeys([...currentKeys, data.id]);
        }

        switch (command) {
          case "create_md":
            createMd(data.path);
            break;
          case "create_folder":
            createFolder(data.path);
            break;
          case "upload_file":
            onUpload?.("file", data.path);
            break;
          case "upload_folder":
            onUpload?.("folder", data.path);
            break;
        }
      },
      [createMd, createFolder, onUpload],
    );

    // Sort files - accepts array of file ids and their sort values
    const sortFilesByIds = useCallback(
      async (fileIds: string[], basePath: string) => {
        await filesApi.sort({
          files: fileIds.map((id, index) => ({
            id,
            sort: index + 2,
          })),
        });
      },
      [],
    );

    // Get siblings at a path (files at the same level)
    const getSiblingsAtPath = useCallback(
      (basePath: string): FileItem[] => {
        if (basePath === "") {
          return treeFiles;
        }
        const parent = findNodeInPath(basePath, treeFiles);
        return parent?.children || [];
      },
      [treeFiles, findNodeInPath],
    );

    // Handle node drop
    // Ant Design Tree onDrop parameters:
    // - dropToGap: boolean - true if dropped in gap, false if dropped inside
    // - dropPosition: -1 | 0 | 1 - -1: above, 0: inside, 1: below
    const handleDrop: TreeProps["onDrop"] = async (info) => {
      const { node: dropNode, dragNode, dropPosition, dropToGap } = info;

      const dropData = dropNode as any;
      const dragData = dragNode as any;

      // Get file data from store
      const dragFile = files.find((f) => f.id === dragData.key);
      const dropFile = files.find((f) => f.id === dropData.key);

      if (!dragFile || !dropFile) return;

      // 判断是否应该放入文件夹内部：
      // 1. Ant Design 认为是内部放置 (dropToGap=false)
      // 2. 或者我们检测到鼠标在文件夹中心区域 (dragOverFolderIdRef === dropFile.id)
      const shouldDropInside =
        !dropToGap ||
        (dropFile.isfolder && dragOverFolderIdRef.current === dropFile.id);

      if (shouldDropInside) {
        // Drop inside a folder (become child of dropNode)
        const newPath = `${dropFile.path}/${dragFile.name}${dragFile.isfile ? ".md" : ""}`;
        await renameFileAction(dragFile.id, newPath);

        // Wait for files state to refresh before sorting
        await loadFilesAll();

        // Sort the children of target folder
        const children = getSiblingsAtPath(dropFile.path);
        const childIds = [...children.map((f) => f.id), dragFile.id];
        await sortFilesByIds(childIds, dropFile.path);

        // Expand the target folder
        if (!expandedKeys.includes(dropFile.id)) {
          setExpandedKeys([
            ...expandedKeys,
            dropFile.id,
          ]);
        }
      } else {
        // Drop in gap (before or after dropNode)
        // dropPosition: -1 = before, 1 = after
        const targetBasePath = dropFile.base_path;

        // First, move to the target directory if cross-level
        const isSameLevel = dragFile.base_path === dropFile.base_path;
        if (!isSameLevel) {
          const newPath = `${targetBasePath}/${dragFile.name}${dragFile.isfile ? ".md" : ""}`;
          await renameFileAction(dragFile.id, newPath);
          // Wait for files state to refresh before sorting
          await loadFilesAll();
        }

        // Get siblings at target level and calculate new order
        const siblings = getSiblingsAtPath(targetBasePath);
        const siblingIds = siblings.map((f) => f.id);

        // Remove dragged item from current position if same level
        if (isSameLevel) {
          const dragIdx = siblingIds.indexOf(dragFile.id);
          if (dragIdx !== -1) {
            siblingIds.splice(dragIdx, 1);
          }
        }

        // Find position of drop target in the list
        const dropIdx = siblingIds.indexOf(dropFile.id);
        if (dropIdx !== -1) {
          // Insert at correct position
          // dropPosition = -1: insert BEFORE dropFile (at dropIdx)
          // dropPosition = 1: insert AFTER dropFile (at dropIdx + 1)
          const insertIdx = dropPosition === -1 ? dropIdx : dropIdx + 1;
          siblingIds.splice(insertIdx, 0, dragFile.id);
          await sortFilesByIds(siblingIds, targetBasePath);
        }
      }

      // Clear drag over state（同时取消挂起的 rAF，避免视觉遗留）
      clearDragOverFolderId();

      // Refresh to show changes
      refreshParentNode("");
    };

    // Handle drag enter - auto expand folder when hovering
    const onDragEnter: TreeProps["onDragEnter"] = (info) => {
      const nodeData = info.node as any;
      const fileData = files.find((f) => f.id === nodeData.key);

      // Clear any existing timer
      clearTimeout(dragExpandTimerRef.current);

      // Set drag over folder for visual feedback
      if (fileData && fileData.isfolder) {
        setDragOverFolderId(fileData.id);
      }

      // Auto-expand folder after short delay when dragging over it
      if (
        fileData &&
        fileData.isfolder &&
        !expandedKeys.includes(fileData.id)
      ) {
        dragExpandTimerRef.current = window.setTimeout(() => {
          if (!expandedKeys.includes(fileData.id)) {
            setExpandedKeys([
              ...expandedKeys,
              fileData.id,
            ]);
          }
        }, 500);
      }
    };

    // Handle drag leave - clear expand timer and drag over state
    const onDragLeave: TreeProps["onDragLeave"] = (info) => {
      clearTimeout(dragExpandTimerRef.current);
      // 检查 ref（同步），避免视觉遗留。离开时清掉 ref + 取消挂起的 rAF。
      const nodeData = info.node as any;
      if (nodeData.key === dragOverFolderIdRef.current) {
        clearDragOverFolderId();
      }
    };

    // Handle drag end - clear drag over state
    const onDragEnd: TreeProps["onDragEnd"] = () => {
      clearDragOverFolderId();
    };

    // Allow drop check
    // Ant Design Tree allowDrop: returns true to allow drop, false to deny
    // options: { dragNode, dropNode, dropPosition } where dropPosition: -1 | 0 | 1
    // -1: drop in gap ABOVE, 0: drop INSIDE, 1: drop in gap BELOW
    const allowDrop: TreeProps["allowDrop"] = ({
      dropNode,
      dropPosition,
      dragNode,
    }) => {
      const nodeData = dropNode as any;

      // dropPosition === 0 means dropping INSIDE the node
      if (dropPosition === 0) {
        // Check if target node is a folder by looking up in our data
        const fileData = files.find((f) => f.id === nodeData.key);
        // Only allow dropping inside folders (isfolder=true), not files
        return !!(fileData && fileData.isfolder);
      }
      return true;
    };

    // Handle node title click —— 文件夹与文件一致：单击即选中并导航进入。
    // 展开/收起子节点仅由左侧箭头（onExpand）负责，不再"首次点击只展开"。
    const handleNodeTitleClick = useCallback(
      (file: FileItem, e: React.MouseEvent) => {
        e.stopPropagation();
        handleView(file);
      },
      [handleView],
    );

    // 注：不在 onSelect 中处理导航 —— 让 handleNodeTitleClick 负责，
    // 否则 AntD Tree 的选中 + 自定义点击会触发双重跳转。

    const onExpand: TreeProps["onExpand"] = (expandedKeys, info) => {
      const nodeData = info.node as any;
      // 文件树扁平顺序下用 find 直查节点 —— O(n) 但仅在折叠/展开时触发
      const file = files.find((f) => f.id === nodeData.key);

      if (info.expanded) {
        // Node expanded - add to expanded keys
        setExpandedKeys(expandedKeys as string[]);
        // 懒加载：展开目录时才拉该层子项（已加载过则直接命中缓存）
        if (file?.isfolder) {
          void loadDir(file.path);
        }
      } else {
        // Node collapsed - remove all children keys recursively
        if (file && file.isfolder) {
          // Get all descendant IDs
          const getAllChildIds = (node: FileItem): string[] => {
            const ids: string[] = [];
            if (node.children) {
              for (const child of node.children) {
                ids.push(child.id);
                ids.push(...getAllChildIds(child));
              }
            }
            return ids;
          };

          const childIds = getAllChildIds(file);
          const filteredKeys = (expandedKeys as string[]).filter(
            (key) => !childIds.includes(key),
          );
          setExpandedKeys(filteredKeys);
        } else {
          setExpandedKeys(expandedKeys as string[]);
        }
      }
    };

    // Filter tree by keyword
    const filter = useCallback((keyword: string) => {
      setSearchValue(keyword);
      // Ant Design Tree doesn't have built-in filter, we'd need to implement custom filtering
      // For now, just store the search value
    }, []);

    // Expose methods via ref
    useImperativeHandle(ref, () => ({
      renameFile: openRenameModal,
      createFolder,
      createMd,
      deleteFile,
      editFile: handleEditFile,
      router: handleView,
      newTab: (data: FileItem) => {
        const url = buildUrl(
          `/library/${libraryId}/${data.isfile ? "file" : "folder"}/${data.id}`,
        );
        return window.open(url, "_blank");
      },
      filter,
      command: handleFolderCommand,
      moveTo: openMoveToModal,
      scrollToNode: (nodeId: string) => scrollTreeToTarget(nodeId),
    }));

    // Build tree data from already-structured tree files
    const buildTreeData = useCallback(
      (treeFiles: FileItem[]): TreeDataNode[] => {
        const processNode = (file: FileItem): TreeDataNode => {
          const isEditing = editingNodeId === file.id;

          return {
            key: file.id,
            title: (
              <div
                className={`catalog-tree-node group${dragOverFolderId === file.id && file.isfolder ? " drag-over-folder" : ""}`}
                onClick={(e) => handleNodeTitleClick(file, e)}
                onMouseEnter={() => prefetchOnHover(file)}
                onMouseLeave={cancelHoverPrefetch}
                onDragOver={(e) => {
                  // 仅���节点中心区域设置蓝色背景（用于放入文件夹）
                  // 边缘区域（上方/下方 8px）不触发，保持间隙排序行为
                  if (file.isfolder) {
                    const rect = e.currentTarget.getBoundingClientRect();
                    const y = e.clientY - rect.top;
                    const edgeThreshold = 8;
                    const inCenter =
                      y > edgeThreshold && y < rect.height - edgeThreshold;
                    // 内部去重 + rAF 节流，调用成本低
                    setDragOverFolderId(inCenter ? file.id : null);
                  }
                }}
              >
                <div className="flex-none size-5 flex items-center">
                  <SafeImage className="size-4" src={file.icon} alt="" />
                </div>
                {isEditing ? (
                  <input
                    ref={inlineInputRef}
                    value={editingNodeValue}
                    onChange={(e) => setEditingNodeValue(e.target.value)}
                    className="text-sm text-[#1D1E1F] px-1 py-0.5 border rounded outline-none bg-white inline-edit-input"
                    style={{ borderColor: "rgba(50, 150, 250, 1)" }}
                    onBlur={() => handleInlineEditSave(file, editingNodeValue)}
                    onKeyDown={(e) => {
                      if (e.key === "Escape") {
                        stopInlineEdit();
                      } else if (e.key === "Enter") {
                        e.preventDefault();
                        handleInlineEditSave(file, editingNodeValue);
                      }
                    }}
                    autoFocus
                    onClick={(e) => e.stopPropagation()}
                  />
                ) : (
                  <Tooltip
                    title={file.name}
                    placement="right"
                    styles={{ root: { marginLeft: "28px" } }}
                  >
                    <p className="flex-1 min-w-0 text-sm text-[#1D1E1F] truncate">
                      {file.name}
                    </p>
                  </Tooltip>
                )}
                {/* 语料视图：权限未达「可编辑知识&语料」的节点上锁，提示无法编辑语料 */}
                {fileViewType === "chunk" &&
                  file.permission < PERMISSION_TYPE.edit_all && (
                    <Tooltip
                      title={
                        checkKMPermission(
                          file.permission as PermissionType,
                          PERMISSION_TYPE.edit_all,
                        ).message
                      }
                      placement="right"
                    >
                      <span className="flex-none ml-1 flex items-center text-[#979799]">
                        <SvgIcon name="lock" size={14} />
                      </span>
                    </Tooltip>
                  )}
                {file.permission >= PERMISSION_TYPE.viewer && !isEditing && (
                  <div
                    className="node-actions hidden group-hover:flex"
                    onClick={(e) => {
                      e.stopPropagation();
                      e.preventDefault();
                    }}
                  >
                    <FilePermission
                      permission={file.permission}
                      resource={file}
                      required={PERMISSION_TYPE.edit_knowledge}
                    >
                      <Dropdown
                        menu={{
                          items: [
                            {
                              key: "rename",
                              label: t("action.rename"),
                            },
                            {
                              key: "move-to",
                              label: t("action.move_to"),
                            },
                            {
                              key: "delete",
                              label: t("action.del"),
                              danger: true,
                            },
                          ],
                          onClick: ({ key }) => handleTreeCommand(key, file),
                        }}
                        trigger={["click"]}
                        placement="bottomRight"
                      >
                        <span
                          onClick={(e) => {
                            e.stopPropagation();
                            e.preventDefault();
                          }}
                          className="action-btn"
                        >
                          <SvgIcon name="more-h" size={16} />
                        </span>
                      </Dropdown>
                    </FilePermission>

                    {file.isfolder && (
                      <FilePermission
                        permission={file.permission}
                        resource={file}
                        required={PERMISSION_TYPE.edit_knowledge}
                      >
                        <CatalogDropdown
                          filter="all"
                          onCreateMd={() => createMd(file.path)}
                          onCreateFolder={() => createFolder(file.path)}
                          onUploadFile={() => onUpload?.("file", file.path)}
                          onUploadFolder={() => onUpload?.("folder", file.path)}
                        >
                          <span
                            onClick={(e) => {
                              e.stopPropagation();
                              e.preventDefault();
                            }}
                            className="action-btn"
                          >
                            <SvgIcon name="plus" size={16} />
                          </span>
                        </CatalogDropdown>
                      </FilePermission>
                    )}
                  </div>
                )}
              </div>
            ),
            isLeaf: file.isfile,
            // Ensure folders always have children array (even empty) so Tree recognizes them as expandable
            children: file.isfolder
              ? file.children?.map((child) => processNode(child)) || []
              : undefined,
          };
        };

        return treeFiles.map((file) => processNode(file));
      },
      [
        prefetchOnHover,
        cancelHoverPrefetch,
        editingNodeId,
        editingNodeValue,
        dragOverFolderId,
        setDragOverFolderId,
        stopInlineEdit,
        handleInlineEditSave,
        handleTreeCommand,
        createMd,
        createFolder,
        onUpload,
        handleNodeTitleClick,
        fileViewType,
      ],
    );

    const treeData = useMemo(
      () => buildTreeData(treeFiles),
      [treeFiles, buildTreeData],
    );

    return (
      <div className={`py-4 flex flex-col ${className || ""}`}>
        {/* Header */}
        <div className="flex-none px-4 flex items-center gap-2 mb-1">
          <div className="flex-1 text-xs text-[#4F5052]">
            {t("common.catalog")}
          </div>

          <LibraryPermission required={PERMISSION_TYPE.edit_knowledge}>
            <CatalogDropdown onCommand={handleCommand}>
              <div className="size-5 flex items-center justify-center rounded cursor-pointer hover:bg-[#F2F2F2]">
                <SvgIcon name="plus" size={16} />
              </div>
            </CatalogDropdown>
          </LibraryPermission>
        </div>

        {/* Tree */}
        <div
          ref={treeContainerRef}
          className="flex-1 px-4 overflow-x-hidden overflow-hidden relative"
        >
          {treeData.length > 0 ? (
            <Tree
              ref={treeRef}
              blockNode
              virtual
              height={treeHeight}
              itemHeight={36}
              // 关闭 rc-tree 的可聚焦 input：避免在用户操作节点上的 + / 下拉菜单时，
              // 焦点回落到树隐藏 input 触发 onFocus → onActiveChange(visibleSelectedKey) →
              // scrollTo(当前选中节点)，把用户已手动滚到的位置强行拉回最上面。
              // 导航通过 onClick(handleNodeTitleClick) 完成，不需要键盘焦点；拖拽与鼠标交互不受影响。
              focusable={false}
              treeData={treeData}
              selectedKeys={
                currentFileId ? [currentFileId] : []
              }
              expandedKeys={expandedKeys}
              onExpand={onExpand}
              expandAction={false}
              draggable={{
                icon: false,
                nodeDraggable: (node) => {
                  return !editingNodeId;
                },
              }}
              onDrop={handleDrop}
              allowDrop={allowDrop}
              onDragEnter={onDragEnter}
              onDragLeave={onDragLeave}
              onDragEnd={onDragEnd}
              className="library-documents-tree"
              style={{
                "--ant-tree-title-height": "34px",
                "--ant-tree-indent-size": "12px",
                "--ant-tree-switcher-size": "20px",
              }}
            />
          ) : (
            <div className="catalog-empty">
              <div className="catalog-empty-icon">
                <SvgIcon name="inside-share" size={80} className="!size-20" />
              </div>
              <p className="catalog-empty-text">
                暂无内容，点击{" "}
                <SvgIcon name="plus" size={14} className="mx-1" /> 新建
              </p>
            </div>
          )}
        </div>

        {/* Rename Modal */}
        <Modal
          open={renameModalVisible}
          title={t("action.rename")}
          onOk={handleRenameConfirm}
          onCancel={() => setRenameModalVisible(false)}
          okText={t("action.confirm")}
          cancelText={t("action.cancel")}
        >
          <div className="py-4">
            <Input
              value={renameValue}
              onChange={(e) => setRenameValue(e.target.value)}
              placeholder={
                renamingFile?.isfile
                  ? t("common.file_name")
                  : t("common.files_name")
              }
              onPressEnter={handleRenameConfirm}
            />
          </div>
        </Modal>

        {/* 移动到 Modal */}
        <MoveToModal
          open={moveToModalVisible}
          sourceItem={moveToSourceItem}
          fetchDirs={moveToFetchDirs}
          onConfirm={handleMoveToConfirm}
          onCancel={() => {
            setMoveToModalVisible(false);
            setMoveToSourceItem(null);
          }}
          title={libraryName}
        />
      </div>
    );
  },
);
