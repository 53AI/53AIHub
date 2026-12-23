import { create } from 'zustand'
import { CHUNK_STATUS, RUN_STATUS, type RunStatus } from '@/constants/chunk'

import filesApi, { type FileItem } from '@/api/modules/files'
import { type SpaceItem, spacesApi } from '@/api/modules/spaces'
import chunksApi, { type KnowledgeChunk } from '@/api/modules/chunks'
import { LibraryItem, librariesApi } from '@/api/modules/libraries'
import { type PermissionItem } from '@/api/modules/permissions'
import { formatFile, buildFileTree } from '@/api/modules/files/transform'
import { PERMISSION_TYPE } from '@/components/KMPermission/constant'

import { getSimpleDateFormatString, cacheManager as cache, CacheMode } from '@km/shared-utils'

// Types
export interface UploadItem {
  id: string
  file: File
  status: 'waiting' | 'uploading' | 'paused' | 'completed' | 'error' | 'cancelled'
  progress: number
  icon?: string
  error?: string
  abortController?: AbortController | { signal: { aborted: boolean }; abort: () => void }
  startTime?: number
  folder?: string
  batchId: string
  uploadToken: string
  fileUploadId: string
  fileId: string
  // 用于内存管理
  progressTimer?: ReturnType<typeof setInterval>
  pendingProgress?: number
  duplicateMode?: 'replace' | 'sequence'
  // 秒传命中标记：上传时不传 file 二进制，仅传 hash；由后端复用已有 UploadFile
  instantUploaded?: boolean
  // 文件 SHA-256（秒传预检计算，用于传给 batchUploadFile 命中复用）
  hash?: string
}

// Helper functions
export const formatLibrary = (library: LibraryItem): LibraryItem & { updated_date: string; updated_at: string } => {
  return {
    ...library,
    name: library.name,
    updated_date: getSimpleDateFormatString({
      date: library.updated_time,
      format: 'MM-DD'
    }),
    updated_at: getSimpleDateFormatString({
      date: library.updated_time,
      format: 'YYYY-MM-DD hh:mm'
    })
  }
}

// Constants
const POLLING_INTERVAL = 5000
const MIN_SIDEBAR_WIDTH = 280
const MAX_SIDEBAR_WIDTH = 480

interface LibraryState {
  // State
  space_id: string
  library_id: string
  siderVisible: boolean
  sidebarCollapsed: boolean
  sidebarWidth: number
  currentFileId: string
  /** 当前预览文件的全量详情（深链接直达时可能不在按层加载的 files 中）；独立于列表，不污染 children 树 */
  currentFileDetail: FileItem | null
  space: SpaceItem | null
  library: LibraryItem | null
  /** 库能力：是否具备“可编辑知识+语料”范围（驱动语料视图切换展示） */
  hasEditCorpusScope: boolean
  chunks: KnowledgeChunk[]
  isRestore: boolean
  restoreContent: string
  fileViewType: 'preview' | 'chunk' | ''
  files: FileItem[]
  pollingTimer: ReturnType<typeof setInterval> | null
  expandedKeys: string[]
  uploadQueue: UploadItem[]
  assistantExpanded: boolean
  assistantCollapsed: boolean
  assistantInstall: boolean
  assistantVisible: boolean // 控制助手面板容器是否显示
  fileRefreshKey: number // 用于触发文件列表刷新
  // Agent 缓存（避免每次打开面板都请求）
  assistantChatAgent: any | null
  assistantMapAgent: any | null
  assistantCustomApps: any[]

  // Getters (computed)
  currentFile: () => FileItem | undefined
  treeFiles: () => FileItem[]
  pureFiles: () => FileItem[]
  pureFolders: () => FileItem[]
  uploadingUploads: () => UploadItem[]
  completedUploads: () => UploadItem[]
  failedUploads: () => UploadItem[]

  // Actions
  loadSpace: () => void
  setLibraryType: (fileViewType: 'preview' | 'chunk' | '') => Promise<void>
  setLibraryId: (library_id: string) => Promise<void>
  loadLibrary: () => Promise<void>
  loadCapabilities: () => Promise<void>
  loadChunks: (file_id: string) => Promise<void>
  deleteChunk: (chunk: KnowledgeChunk) => Promise<void>
  updateChunkContent: (chunk: KnowledgeChunk) => void
  enableChunk: (chunk: KnowledgeChunk) => Promise<void>
  disabledChunk: (chunk: KnowledgeChunk) => Promise<void>
  clearChunks: () => void
  toggleSider: () => void
  setSidebarCollapsed: (collapsed: boolean) => void
  setSidebarWidth: (width: number) => Promise<void>
  loadSidebarWidth: () => Promise<void>
  loadFilesAll: () => Promise<void>
  /** 刷新已加载过的目录（懒加载模式下的“全局刷新”） */
  refreshLoadedDirs: () => Promise<void>
  /** 按目录懒加载：拉取 path 下一层子项并合并进 files（已加载目录直接返回） */
  loadDir: (path: string, force?: boolean) => Promise<void>
  /** 已加载过子项的目录集合 */
  dirLoaded: Record<string, boolean>
  /** 只拉变化文件的轻量状态（轮询用），替代每 5s 重拉整库 */
  refreshFileStatuses: () => Promise<void>
  /** 增量轮询水位：上次同步到的最大 updated_time */
  lastStatusSync: number
  hasProcessingFiles: () => boolean
  startPollingIfNeeded: () => void
  stopPolling: () => void
  loadFile: (file_id: string, force?: boolean) => Promise<FileItem | null>
  updateFile: (file: Partial<FileItem>) => void
  setCurrentFileId: (file_id: string) => Promise<FileItem | undefined>
  createFile: (data: { path: string; name: string; permissions: PermissionItem[] }) => Promise<any>
  findNodesInPath: (path: string, files: FileItem[]) => FileItem[]
  findNodeInPath: (path: string, files: FileItem[]) => FileItem | null
  findNodeInBasePath: (base_path: string, files: FileItem[]) => FileItem[]
  createFolder: (data: { path: string; name: string }) => Promise<any>
  rename: (id: string, path: string) => Promise<any>
  updateFolder: () => void
  deleteFile: (file: FileItem) => Promise<void>
  setExpandedKeys: (keys: string[]) => void
  setUploadQueue: (val: UploadItem[]) => void
  setAssistantExpanded: (expanded: boolean) => void
  setAssistantCollapsed: (collapsed: boolean) => void
  setAssistantInstall: (install: boolean) => void
  setAssistantVisible: (visible: boolean) => void
  setAssistantAgents: (chatAgent: any | null, mapAgent: any | null, customApps: any[]) => void
  clearState: () => void
}

// 目录级单飞：同一目录并发展开/预取时只发一次请求
const dirInFlight = new Map<string, Promise<void>>()

export const useLibraryStore = create<LibraryState>((set, get) => ({
  // Initial state
  library_id: '',
  space_id: '',
  siderVisible: true,
  sidebarCollapsed: false,
  sidebarWidth: MIN_SIDEBAR_WIDTH,
  currentFileId: '',
  currentFileDetail: null,
  space: null,
  library: null,
  hasEditCorpusScope: false,
  chunks: [],
  isRestore: false,
  restoreContent: '',
  fileViewType: 'preview',
  files: [],
  lastStatusSync: 0,
  dirLoaded: {},
  pollingTimer: null,
  expandedKeys: [],
  uploadQueue: [],
  assistantExpanded: false,
  assistantCollapsed: false,
  assistantInstall: false,
  assistantVisible: false,
  fileRefreshKey: 0,
  assistantChatAgent: null,
  assistantMapAgent: null,
  assistantCustomApps: [],

  // Getters
  currentFile: () => {
    const state = get()
    // 详情缓存优先：深链接直达的文件可能不在按层加载的 files 中；
    // 且详情带全量字段与真实权限，列表是 light 数据不能用。
    if (state.currentFileDetail?.id === state.currentFileId) {
      return state.currentFileDetail
    }
    return state.files.find((item) => item.id === state.currentFileId)
  },

  treeFiles: () => {
    const state = get()
    return buildFileTree<FileItem>(state.files)
  },

  pureFiles: () => {
    const state = get()
    return state.files.filter((item) => item.isfile)
  },

  pureFolders: () => {
    const state = get()
    return state.files.filter((item) => !item.isfile)
  },

  uploadingUploads: () => {
    const state = get()
    // 严格只统计正在上传的文件：waiting 属于“待上传”（手动开始上传后才会转为 uploading），
    // 混在一起会把待上传文件误报为“正在上传”
    return state.uploadQueue.filter((item) => item.status === 'uploading')
  },

  completedUploads: () => {
    const state = get()
    return state.uploadQueue.filter((item) => item.status === 'completed')
  },

  failedUploads: () => {
    const state = get()
    return state.uploadQueue.filter((item) => item.status === 'error')
  },

  // Actions
  loadSpace: () => {
    const state = get()
    spacesApi.get(state.space_id).then((data) => {
      set({ space: data })
    })
  },

  setLibraryType: async (fileViewType: 'preview' | 'chunk' | '') => {
    const state = get()
    if (state.fileViewType === fileViewType) return
    set({ fileViewType })
  },

  setLibraryId: async (library_id: string) => {
    const state = get()
    if (state.library_id === library_id) return
    set({ library_id })
    await get().loadLibrary()
  },

  loadLibrary: async () => {
    const state = get()
    await Promise.all([
      librariesApi.get(state.library_id).then((data) => {
        set({ library: data, space_id: data.space_id })
        get().loadSpace()
      }),
      // 能力查询为非关键路径：失败已由 handleError 提示，不应阻断库/文件加载
      // （handleError 恒 reject，若不在此吞掉会把整个 loadLibrary 带崩）
      get().loadCapabilities().catch(() => {}),
    ])
  },

  loadCapabilities: () => {
    const state = get()
    const library_id = state.library_id
    if (!library_id) return Promise.resolve()
    return librariesApi.capabilities(library_id).then((data) => {
      // 库切换竞态守卫：晚返回的旧库响应不得覆盖当前库能力
      if (get().library_id !== library_id) return
      set({ hasEditCorpusScope: Boolean(data?.has_edit_corpus_scope) })
    })
  },

  loadChunks: (file_id: string) => {
    return chunksApi.files.list(file_id).then((data) => {
      set({ chunks: data.chunks })
    })
  },

  deleteChunk: (chunk: KnowledgeChunk) => {
    return chunksApi.delete(chunk.id).then(() => {
      set((state) => ({
        chunks: state.chunks.filter((item) => item.id !== chunk.id)
      }))
    })
  },

  updateChunkContent: (chunk: KnowledgeChunk) => {
    set((state) => ({
      chunks: state.chunks.map((item) => {
        if (item.id === chunk.id) {
          return {
            ...item,
            content: chunk.content
          }
        }
        return item
      })
    }))
  },

  enableChunk: (chunk: KnowledgeChunk) => {
    return chunksApi.enable(chunk.id).then(() => {
      set((state) => {
        const chunks = [...state.chunks]
        const data = chunks.find((item) => item.id === chunk.id)
        if (data) {
          data.status = CHUNK_STATUS.ENABLED
        }
        return { chunks }
      })
    })
  },

  disabledChunk: (chunk: KnowledgeChunk) => {
    return chunksApi.disable(chunk.id).then(() => {
      set((state) => {
        const chunks = [...state.chunks]
        const data = chunks.find((item) => item.id === chunk.id)
        if (data) {
          data.status = CHUNK_STATUS.DISABLED
        }
        return { chunks }
      })
    })
  },

  clearChunks: () => {
    set({ chunks: [] })
  },

  toggleSider: () => {
    set((state) => {
      const newVisible = !state.siderVisible
      return {
        siderVisible: newVisible,
        sidebarCollapsed: newVisible ? false : state.sidebarCollapsed
      }
    })
  },

  setSidebarCollapsed: (collapsed: boolean) => {
    set({ sidebarCollapsed: collapsed })
  },

  setSidebarWidth: async (width: number) => {
    // 限制宽度在 240-480 之间
    const clampedWidth = Math.max(MIN_SIDEBAR_WIDTH, Math.min(MAX_SIDEBAR_WIDTH, width))
    set({ sidebarWidth: clampedWidth })

    // 保存到缓存
    await cache.set('sidebar_width', clampedWidth, 60 * 24 * 30, CacheMode.LOCAL_STORAGE) // 30天过期
  },

  loadSidebarWidth: async () => {
    const cachedWidth = await cache.get<number>('sidebar_width', CacheMode.LOCAL_STORAGE)
    if (cachedWidth && cachedWidth >= MIN_SIDEBAR_WIDTH && cachedWidth <= MAX_SIDEBAR_WIDTH) {
      set({ sidebarWidth: cachedWidth })
    }
  },

  // 兼容旧调用：懒加载模式下不再整库拉取，改为刷新「已展开过的目录」
  loadFilesAll: () => get().refreshLoadedDirs(),

  refreshLoadedDirs: () => {
    const state = get()
    if (!state.library_id) return Promise.resolve()
    const dirs = Object.keys(state.dirLoaded)
    if (dirs.length === 0) return get().loadDir('/')
    return Promise.all(dirs.map((dir) => get().loadDir(dir, true))).then(() => undefined)
  },


  loadDir: (path: string, force: boolean = false) => {
    const state = get()
    if (!state.library_id) return Promise.resolve()
    const libraryId = state.library_id
    // 统一成带前导斜杠的绝对路径：接口返回的 file.path 都是 "/A/B"，而深链接补齐祖先链时
    // 调用方可能传 "A/B"；不归一化会让同一目录出现两个 dirLoaded key，并给后端传错 path 参数。
    const withLeadingSlash = `/${(path || '').replace(/^\/+/, '')}`
    const normalized = withLeadingSlash !== '/' ? withLeadingSlash.replace(/\/$/, '') : '/'
    if (!force && state.dirLoaded[normalized]) return Promise.resolve()
    const inflightKey = `${libraryId}:${normalized}`
    const running = dirInFlight.get(inflightKey)
    if (running) return running
    const basePath = normalized === '/' ? '' : normalized
    let request: Promise<void>
    request = filesApi
      .children({ library_id: libraryId, path: normalized, limit: 200, fields: 'light', with_total: 0 })
      .then((res) => {
        if (get().library_id !== libraryId) return
        const incoming = (res.entries || []).map(formatFile)
        set((s) => ({
          files: [...s.files.filter((f) => f.base_path !== basePath), ...incoming],
          dirLoaded: { ...s.dirLoaded, [normalized]: true },
        }))
        get().startPollingIfNeeded()
        // 不做「根层加载后预取前几个一级目录」：那是额外的 N+1 请求，且定时器不受
        // 组件生命周期约束（切库后仍会发出）。子层统一由展开/悬停/深链接按需触发。
      })
      .finally(() => {
        if (dirInFlight.get(inflightKey) === request) dirInFlight.delete(inflightKey)
      })
    dirInFlight.set(inflightKey, request)
    return request
  },

  refreshFileStatuses: async () => {
    const state = get()
    if (!state.library_id) return
    const rows = await filesApi.statuses({
      library_id: state.library_id,
      updated_after: state.lastStatusSync || undefined,
    })
    if (!rows || rows.length === 0) {
      // 没有变化也要检查是否还需要继续轮询
      if (!get().hasProcessingFiles()) get().stopPolling()
      return
    }
    const byId = new Map(rows.map((row) => [row.id, row]))
    let maxUpdated = state.lastStatusSync
    const files = state.files.map((file) => {
      const row = byId.get(file.id)
      if (!row) return file
      maxUpdated = Math.max(maxUpdated, row.updated_time || 0)
      const updatedTime = row.updated_time || file.updated_time
      return {
        ...file,
        updated_time: updatedTime,
        updated_at: getSimpleDateFormatString({
          date: updatedTime,
          format: 'YYYY-MM-DD hh:mm',
        }),
        cleaning_info: row.cleaning_rule_info
          ? JSON.parse(row.cleaning_rule_info)
          : null,
      }
    })
    set({ files, lastStatusSync: maxUpdated })
    if (!get().hasProcessingFiles()) get().stopPolling()
  },

  hasProcessingFiles: () => {
    const state = get()
    return state.files.some(file => [RUN_STATUS.PROCESSING, RUN_STATUS.PENDING].includes(file.cleaning_info?.status as RunStatus))
  },

  startPollingIfNeeded: () => {
    get().stopPolling() // 先停止现有的轮询

    if (get().hasProcessingFiles()) {
      const timer = setInterval(() => {
        get().refreshFileStatuses()
      }, POLLING_INTERVAL)
      set({ pollingTimer: timer })
    }
  },

  stopPolling: () => {
    const state = get()
    if (state.pollingTimer) {
      clearInterval(state.pollingTimer)
      set({ pollingTimer: null })
    }
  },

  loadFile: (file_id: string, force: boolean = false) => {
    return filesApi.get(file_id).then((data) => {
      const file = formatFile(data)
      set((state) => {
        const files = [...state.files]
        const fileIndex = files.findIndex(item => item.id === file_id)
        if (fileIndex !== -1) {
          // 使用对象展开和替换来确保响应式更新
          if (force) {
            files[fileIndex] = {
              ...file,
              permission: files[fileIndex].permission,
              is_favorite: files[fileIndex].is_favorite,
              file_url: files[fileIndex].file_url
            }
          } else if (file.isfile) {
            files[fileIndex] = {
              ...files[fileIndex],
              name: file.name,
              base_path: file.base_path,
              file_ext: file.file_ext,
              file_mime: file.file_mime,
              file_type: file.file_type,
              icon: file.icon,
              file_hash: file.file_hash,
              file_size: file.file_size,
              is_favorite: file.is_favorite,
              last_body_time: file.last_body_time,
              parse_type: file.parse_type,
              parsing_status: file.parsing_status,
              updated_at: file.updated_at,
              updated_time: file.updated_time,
              file_url: file.file_url,
              cleaning_info: file.cleaning_info,
              // 单文件接口未下发 permission 时 formatFile 兜底为 loading，
              // 不能用它覆盖列表中已有的真实权限
              permission: file.permission === PERMISSION_TYPE.loading
                ? files[fileIndex].permission
                : file.permission
            }
          } else {
            files[fileIndex] = {
              ...files[fileIndex],
              is_favorite: file.is_favorite,
            }
          }
        }
        return { files }
      })

      return file
    })
  },

  updateFile: (file: Partial<FileItem>) => {
    set((state) => {
      const files = [...state.files]
      const fileIndex = files.findIndex(item => item.id === file.id)
      if (fileIndex !== -1) {
        files[fileIndex] = {
          ...files[fileIndex],
          ...file
        }
      }
      return { files }
    })
  },

  setCurrentFileId: async (file_id: string) => {
    const state = get()
    if (state.currentFileId === file_id && state.currentFileDetail?.id === file_id) {
      return state.currentFileDetail
    }
    try {
      // 列表已瘦身（fields=light），详情必须强制拉全量，否则 summary/questions/knowledge_map 为空
      const file = await get().loadFile(file_id, true)
      // 详情单独缓存，不写入 files 列表：列表是 children 按层懒加载的 light 数据，
      // 深链接直达的文件可能不在其中；若把它塞进 files 会污染树结构且重复。
      // currentFile() 优先读此详情缓存，解决深链接找不到文件 → loading → 右侧空白。
      set({ currentFileId: file_id, currentFileDetail: file ?? null })
      return file || undefined
    } catch (_error) {
      set({ currentFileId: file_id, currentFileDetail: null })
      return undefined
    }
  },

  createFile: (data: { path: string; name: string; permissions: PermissionItem[] }) => {
    const state = get()
    return filesApi.create({
      path: `${data.path}/${data.name}`,
      type: 1,
      library_id: state.library_id,
      permissions: data.permissions
    })
  },

  findNodesInPath: (path: string, files: FileItem[]): FileItem[] => {
    for (let i = 0; i < files.length; i++) {
      const element = files[i]
      if (element.path === path) {
        return element.children || []
      }
      if (element.children) {
        const result = get().findNodesInPath(path, element.children)
        if (result.length > 0) {
          return result
        }
      }
    }
    return []
  },

  findNodeInPath: (path: string, files: FileItem[]): FileItem | null => {
    for (let i = 0; i < files.length; i++) {
      const element = files[i]
      if (element.path === path) {
        return element
      }
      if (element.children) {
        const result = get().findNodeInPath(path, element.children)
        if (result) {
          return result
        }
      }
    }
    return null
  },

  findNodeInBasePath: (base_path: string, files: FileItem[]): FileItem[] => {
    const result: FileItem[] = []
    for (let i = 0; i < files.length; i++) {
      const element = files[i]
      if (element.base_path === base_path) {
        result.push(element)
      }
      if (element.children) {
        const childResult = get().findNodeInBasePath(base_path, element.children)
        if (childResult.length > 0) {
          result.push(...childResult)
        }
      }
    }
    return result
  },

  createFolder: (data: { path: string; name: string }) => {
    const state = get()
    return filesApi.create({
      path: `${data.path}/${data.name}`,
      type: 0,
      library_id: state.library_id,
      permissions: []
    })
  },

  rename: (id: string, path: string) => {
    return filesApi.rename({
      id,
      path
    }).then(() => {
      // 触发文件列表刷新
      set((state) => ({ fileRefreshKey: state.fileRefreshKey + 1 }))
      // 清除 Space 弹窗知识目录文件缓存
      const libraryId = get().library_id
      if (libraryId) {
        cache.delete(`files_all_${libraryId}_root`)
      }
    })
  },

  updateFolder: () => {
    // 实现时应清除相关缓存
  },

  deleteFile: (file: FileItem) => {
    return filesApi.delete(file.id).then((res) => {
      // 懒加载模式下只刷新被删文件所在目录
      get().loadDir(file.base_path || '/', true)
      // 清除 Space 弹窗知识目录文件缓存
      const libraryId = get().library_id
      if (libraryId) {
        cache.delete(`files_all_${libraryId}_root`)
      }
    })
  },

  setExpandedKeys: (keys: string[]) => {
    // 内容等值守卫：展开态未变化时跳过 set，避免下拉菜单/创建回调每次无差别触发 Tree 重渲染
    const prev = get().expandedKeys
    if (keys.length !== prev.length || keys.some((k, i) => k !== prev[i])) {
      set({ expandedKeys: keys })
    }
  },

  setUploadQueue: (val: UploadItem[]) => {
    set({ uploadQueue: val })
  },

  setAssistantExpanded: (expanded: boolean) => {
    set({ assistantExpanded: expanded })
  },

  setAssistantCollapsed: (collapsed: boolean) => {
    set({ assistantCollapsed: collapsed })
  },

  setAssistantInstall: (install: boolean) => {
    set({ assistantInstall: install })
  },

  setAssistantVisible: (visible: boolean) => {
    set({ assistantVisible: visible })
  },

  setAssistantAgents: (chatAgent: any | null, mapAgent: any | null, customApps: any[]) => {
    set({ assistantChatAgent: chatAgent, assistantMapAgent: mapAgent, assistantCustomApps: customApps })
  },

  clearState: () => {
    get().stopPolling()
    set({
      library_id: '',
      space_id: '',
      library: null,
      space: null,
      hasEditCorpusScope: false,
      siderVisible: true,
      sidebarCollapsed: false,
      fileViewType: 'preview',
      currentFileId: '',
      currentFileDetail: null,
      chunks: [],
      files: [],
      dirLoaded: {},
      lastStatusSync: 0,
      isRestore: false,
      expandedKeys: [],
      fileRefreshKey: 0,
      assistantVisible: false,
    })
  },
}))

export type { FileItem, SpaceItem, LibraryItem, KnowledgeChunk }
