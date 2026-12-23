// packages/shared-business/src/chat/components/source/popups/Chunk.tsx

import { CloseOutlined, LinkOutlined } from '@ant-design/icons'
import { SafeImage, SvgIcon } from '@km/shared-components-react'
import { Button, Popover, Spin } from 'antd'
import { forwardRef, useCallback, useEffect, useImperativeHandle, useRef, useState } from 'react'
import { buildLibraryUrl, useChatConfig, useTranslation } from '../../../i18n'
import type { ChunkItem } from '../../../types/message'
import { PopupFullscreenButton, usePopupFullscreen } from './PopupFullscreen'
import './popups.css'

export interface ChunkRef {
  setLibraryInfo: (chunk: ChunkItem | null, type?: string) => void
  hide: () => void
}

export interface ChunkProps {
  /** 虚拟 ref 元素（用于定位弹出位置） */
  virtualRef?: React.RefObject<HTMLElement | null>
  /** 打开文档回调 */
  onOpenLibrary?: (chunk: ChunkItem) => void
  /** 获取 chunk 详情回调（用于从 API 获取完整内容） */
  fetchChunkDetail?: (
    chunkId: string
  ) => Promise<{ content: string; token_count?: number; chunk_index?: number }>
  /** 获取 wiki 页面详情回调（用于动态知识：/api/spaces/{space_id}/wiki/pages/{slug}） */
  fetchWikiPageDetail?: (
    chunk: ChunkItem
  ) => Promise<{ content: string; token_count?: number; chunk_index?: number }>
  /** Markdown 渲染回调 */
  renderMarkdown?: (element: HTMLDivElement, content: string) => Promise<void>
  /** 仅展示命中切片，不跳转原文档且不额外请求需文件权限的详情接口（如 Prompt 公开知识库场景） */
  publicSnippetOnly?: boolean
}

const DEFAULT_WIDTH = 600

function deepCopy<T>(obj: T): T {
  if (obj === null || typeof obj !== 'object') return obj
  try {
    return JSON.parse(JSON.stringify(obj))
  } catch {
    return obj
  }
}

/**
 * 单条来源是否来自联网搜索。
 *
 * 必须按 chunk 自身判断：同一条回答里可能同时混有联网搜索结果和知识库片段
 * （例如 rag_stats.type 为 web_search，但 chunks 里含 source_type=document 的文档片段）。
 * 只有 chunk 自身既无 chunk_type 也无 source_type 时，才回退到消息级类型。
 */
function isWebSourceChunk(
  chunk: { chunk_type?: string; source_type?: string } | null | undefined,
  messageType?: string
): boolean {
  if (!chunk) return false
  if (chunk.chunk_type === 'web_search' || chunk.chunk_type === 'web_page') return true
  if (chunk.source_type === 'web') return true
  if (!chunk.chunk_type && !chunk.source_type) return messageType === 'web_search'
  return false
}

/** 只放行 http(s) 外链：知识库 chunk 的 file_path 是服务器文件系统路径，不能当外链打开 */
function toExternalUrl(raw?: string): string | null {
  const value = raw?.trim()
  return value && /^https?:\/\//i.test(value) ? value : null
}

interface ChunkInfo extends ChunkItem {
  token_count?: number
  chunk_index?: number
  library_icon?: string
  space_name?: string
  title?: string
  page_type?: string
  version_no?: number
}

const Chunk = forwardRef<ChunkRef, ChunkProps>(
  (
    {
      virtualRef,
      onOpenLibrary,
      fetchChunkDetail,
      fetchWikiPageDetail,
      renderMarkdown,
      publicSnippetOnly = false
    },
    ref
  ) => {
    const { t } = useTranslation()
    const config = useChatConfig()
    const [visible, setVisible] = useState(false)
    const [loading, setLoading] = useState(false)
    const [chunk, setChunk] = useState<ChunkInfo | null>(null)
    const [searchType, setSearchType] = useState<string>('web_search')
    const [triggerRect, setTriggerRect] = useState<DOMRect | null>(null)
    const contentRef = useRef<HTMLDivElement>(null)
    // 全屏状态：弹窗关闭时自动复位（见 usePopupFullscreen）
    const { isFullscreen, toggleFullscreen } = usePopupFullscreen(visible)

    const isWebSearch = isWebSourceChunk(chunk, searchType)
    const isRagSearch = !isWebSearch

    // 缓存
    const cacheRef = useRef<
      Map<string, { content: string; token_count?: number; chunk_index?: number }>
    >(new Map())

    useImperativeHandle(ref, () => ({
      setLibraryInfo: (newChunk: ChunkItem | null, type?: string) => {
        if (!newChunk) {
          setVisible(false)
          setChunk(null)
          setTriggerRect(null)
          return
        }
        setSearchType(type || 'web_search')
        const copied = deepCopy(newChunk)
        setChunk({
          ...copied,
          token_count: 0,
          chunk_index: 0
        })
        setLoading(false)

        // 设置触发元素的位置
        if (virtualRef?.current) {
          setTriggerRect(virtualRef.current.getBoundingClientRect())
        }

        // 网页搜索来源直接显示摘要和原文链接，其他类型从 API 获取详情。
        // 判定按 chunk 自身：同一条回答里可能混有知识库片段，它们仍需拉取详情。
        if (isWebSourceChunk(copied, type)) {
          setVisible(true)
          return
        }

        const isWiki = newChunk.chunk_type === ('wiki' as const)

        // 动态知识（wiki）：通过 /api/spaces/{space_id}/wiki/pages/{slug} 拿正文
        if (isWiki) {
          if (fetchWikiPageDetail) {
            const cacheKey = `wiki:${newChunk.wiki_page_id || newChunk.chunk_id}`
            if (cacheKey) {
              const cached = cacheRef.current.get(cacheKey)
              if (cached) {
                setChunk((prev) => (prev ? { ...prev, ...cached } : null))
                setVisible(true)
              } else {
                setLoading(true)
                fetchWikiPageDetail(newChunk)
                  .then((detail) => {
                    cacheRef.current.set(cacheKey, detail)
                    setChunk((prev) => (prev ? { ...prev, ...detail } : null))
                  })
                  .catch(() => {
                    // 获取失败时使用已有数据
                  })
                  .finally(() => {
                    setLoading(false)
                  })
                setVisible(true)
              }
              return
            }
          } else {
            setVisible(true)
          }
        } else if (
          fetchChunkDetail &&
          newChunk.chunk_id &&
          !(publicSnippetOnly && newChunk.content)
        ) {
          // 普通 RAG：有 fetchChunkDetail 回调且有 chunk_id 时，从 API 获取详情
          const cached = cacheRef.current.get(newChunk.chunk_id)
          if (cached) {
            setChunk((prev) => (prev ? { ...prev, ...cached } : null))
            setVisible(true)
          } else {
            setLoading(true)
            fetchChunkDetail(newChunk.chunk_id!)
              .then((detail) => {
                cacheRef.current.set(newChunk.chunk_id!, detail)
                setChunk((prev) => (prev ? { ...prev, ...detail } : null))
              })
              .catch(() => {
                // 获取失败时使用已有数据
              })
              .finally(() => {
                setLoading(false)
              })
            setVisible(true)
          }
        } else {
          setVisible(true)
        }
      },
      hide: () => {
        setVisible(false)
        setTriggerRect(null)
      }
    }))

    // 关闭时清理触发元素位置
    useEffect(() => {
      if (!visible) {
        setTriggerRect(null)
      }
    }, [visible])

    // 渲染 markdown 内容
    useEffect(() => {
      if (visible && chunk?.content && contentRef.current) {
        if (renderMarkdown) {
          // 先清空内容，避免重复渲染导致样式叠加
          contentRef.current.innerHTML = ''
          renderMarkdown(contentRef.current, chunk.content)
        } else {
          // 默认使用 pre-wrap 显示
          contentRef.current.innerHTML = ''
          const pre = document.createElement('pre')
          pre.className = 'whitespace-pre-wrap text-sm'
          pre.textContent = chunk.content
          contentRef.current.appendChild(pre)
        }
      }
    }, [visible, chunk?.content, renderMarkdown])

    // 关闭时清理内容
    useEffect(() => {
      if (!visible && contentRef.current) {
        contentRef.current.innerHTML = ''
      }
    }, [visible])

    const handleOpenLibrary = useCallback(() => {
      if (chunk) {
        // 如果传入了回调，使用回调
        if (onOpenLibrary) {
          onOpenLibrary(chunk)
          return
        }
        // 使用配置构建 URL
        const url = buildLibraryUrl(config, chunk.library_id, chunk.file_id, chunk)
        if (url) {
          window.open(url, '_blank', 'noopener,noreferrer')
        }
      }
    }, [chunk, onOpenLibrary, config])

    const isWikiSearch = chunk?.chunk_type === ('wiki' as const)
    // 只用可外跳的 http(s) 链接；知识库片段的 file_path 是服务器路径，不能当原文地址
    const webSourceUrl = toExternalUrl(chunk?.url) || toExternalUrl(chunk?.file_path)

    const handleOpenOriginal = useCallback(() => {
      if (webSourceUrl) {
        window.open(webSourceUrl, '_blank', 'noopener,noreferrer')
      }
    }, [webSourceUrl])

    const content = chunk ? (
      <div
        className={isFullscreen ? 'flex flex-col w-full h-full overflow-hidden' : 'overflow-hidden'}
        style={isFullscreen ? undefined : { width: `min(${DEFAULT_WIDTH}px, calc(100vw - 32px))` }}
      >
        {/* Header */}
        <div className="flex items-center justify-between mb-3">
          <div className="flex items-center gap-2 overflow-hidden">
            {isWikiSearch ? (
              <>
                <div className="flex-shrink-0 size-5 rounded bg-[#EDF3FF] flex items-center justify-center text-[#2563EB]">
                  <SvgIcon name="doc-detail" size={16} />
                </div>
                <h3 className="flex-1 text-base text-[#1D1E1F] truncate">{chunk.title}</h3>
              </>
            ) : isWebSearch ? (
              <>
                <div className="flex-shrink-0 size-5 rounded bg-[#EDF3FF] flex items-center justify-center text-[#2563EB]">
                  <LinkOutlined />
                </div>
                <h3 className="flex-1 text-base text-[#1D1E1F] truncate">
                  {chunk.file_name || chunk.title || chunk.url || chunk.file_path}
                </h3>
              </>
            ) : (
              <>
                <SafeImage
                  className="size-5"
                  src={(isRagSearch ? chunk.file_icon : chunk.library_icon) || ''}
                  alt=""
                />
                <h3 className="flex-1 text-base text-[#1D1E1F] truncate">
                  {isRagSearch ? chunk.file_name : chunk.library_name}
                </h3>
              </>
            )}

            {isWikiSearch ? (
              <>
                <div className="h-5 bg-[#F0F5FF] px-2 rounded flex items-center text-sm text-[#2563EB]">
                  {chunk.page_type}
                </div>
                <span className="text-sm text-[#999999]">V{chunk.version_no || 0}</span>
              </>
            ) : (
              isRagSearch && (
                <>
                  <span className=" text-sm text-[#999999]">#{(chunk.chunk_index || 0) + 1}</span>
                  <div className="h-2.5 w-px bg-[#dbdbdb]"></div>
                  <span className="text-sm text-[#999999]">{chunk.token_count || 0} Token</span>
                </>
              )
            )}
          </div>
          <div className="flex items-center flex-none">
            <PopupFullscreenButton isFullscreen={isFullscreen} onToggle={toggleFullscreen} />
            <Button
              type="link"
              size="small"
              onClick={() => setVisible(false)}
              className="text-gray-400 hover:text-gray-600"
            >
              <CloseOutlined />
            </Button>
          </div>
        </div>

        {/* Content */}
        <div
          className={
            isFullscreen ? 'flex-1 min-h-0 overflow-auto' : 'max-h-[min(24rem,60vh)] overflow-auto'
          }
        >
          <Spin spinning={loading}>
            <div className="text-sm leading-6 text-gray-700" ref={contentRef}>
              {loading ? null : chunk.content || ''}
            </div>
          </Spin>
        </div>

        {/* Footer: 两类来源统一按钮样式；左下角 web 留空，右下角按类型给出原文/文档入口 */}
        <div className="flex items-center justify-between mt-4">
          <div className="flex-1 flex items-center gap-1.5 overflow-hidden">
            {isRagSearch &&
              (isWikiSearch ? (
                <span className="flex-1 text-sm text-[#1D1E1F] truncate">
                  {chunk.space_name && `${chunk.space_name}`}
                </span>
              ) : (
                <span className="flex-1 text-sm text-[#1D1E1F] truncate">
                  {chunk.space_name && `${chunk.space_name}/`}
                  {chunk.library_name}
                </span>
              ))}
          </div>
          {isRagSearch ? (
            publicSnippetOnly ? (
              <span className="text-xs text-[#999999] flex-none">仅支持查看引用片段</span>
            ) : (
              <Button color="primary" variant="filled" onClick={handleOpenLibrary}>
                {isWikiSearch ? '查看 Wiki' : t('source.view_document')}
                <SvgIcon name="share"></SvgIcon>
              </Button>
            )
          ) : webSourceUrl ? (
            <Button color="primary" variant="filled" onClick={handleOpenOriginal}>
              查看原文
              <SvgIcon name="share"></SvgIcon>
            </Button>
          ) : null}
        </div>
      </div>
    ) : null

    // 触发 span 定位到虚拟 ref 元素的位置
    const triggerStyle: React.CSSProperties = triggerRect
      ? {
          position: 'fixed',
          left: triggerRect.left,
          top: triggerRect.top,
          width: Math.max(triggerRect.width, 1),
          height: Math.max(triggerRect.height, 1),
          pointerEvents: 'none',
          zIndex: -1
        }
      : { display: 'none' }

    return (
      <Popover
        open={visible}
        onOpenChange={(open) => {
          if (!open) {
            setVisible(false)
            setTriggerRect(null)
          }
        }}
        placement="bottomLeft"
        trigger="click"
        content={content}
        classNames={{
          root: isFullscreen ? 'source-popover-fullscreen' : undefined,
          container: '!p-4'
        }}
        // bottomLeft 等边缘 placement 默认只有翻转（adjustX/Y）没有视口内平移（shiftX/Y），
        // 弹层在移动端可能显示不全；补充 shift 让 rc-trigger 强制将弹层限制在视口内
        align={{ overflow: { adjustX: true, adjustY: true, shiftX: true, shiftY: true } }}
      >
        <span style={triggerStyle} />
      </Popover>
    )
  }
)

Chunk.displayName = 'Chunk'

export default Chunk
