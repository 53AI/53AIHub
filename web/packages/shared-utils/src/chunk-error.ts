/**
 * Chunk 加载失败处理
 *
 * 场景：代码部署后旧 chunk 文件被删除，
 *       用户浏览器中缓存的旧页面路由切换时无法加载新 chunk
 *
 * 方案：检测到 chunk 加载失败后强制刷新页面
 */

const STORAGE_KEY = 'chunk_reload_timestamp'
const RELOAD_COOLDOWN = 10000 // 10秒内不重复刷新

let isHandling = false
let bannerEl: HTMLDivElement | null = null

type ChunkErrorListener = (error: Error) => void
const chunkErrorListeners = new Set<ChunkErrorListener>()

/** 订阅 chunk 加载失败（由 error-reporter 在上报器初始化时挂载，刷新前先把错误发出去） */
export function onChunkLoadError(listener: ChunkErrorListener): () => void {
  chunkErrorListeners.add(listener)
  return () => {
    chunkErrorListeners.delete(listener)
  }
}

function notifyChunkErrorListeners(error: Error): void {
  for (const listener of chunkErrorListeners) {
    try {
      listener(error)
    } catch {
      // 上报失败不影响刷新主流程
    }
  }
}

/**
 * 安全访问 localStorage。
 *
 * 企业微信内置浏览器（iOS WKWebView）在隐私模式 / 禁用网站数据时，直接访问
 * `localStorage` 会抛 SecurityError。旧实现没做保护：
 * `handleChunkLoadError` 在 `setItem` 处抛错 → `showBanner` 已执行但
 * `setTimeout` 没执行 → 蓝条永久停留、页面永不刷新，用户彻底卡死。
 * 取不到就返回 null，冷却机制降级为「无冷却」（宁可不冷却也不能卡死）。
 */
function safeStorage(): Storage | null {
  try {
    const storage = window.localStorage
    const probe = '__chunk_storage_probe__'
    storage.setItem(probe, '1')
    storage.removeItem(probe)
    return storage
  } catch {
    return null
  }
}

/**
 * 渲染顶部提示条。
 *
 * @param manual 是否手动模式（冷却命中 / 已在处理中时，不再静默等刷新，
 *               而是给用户一个可点击的"立即刷新"按钮，避免长时间白屏卡死）
 */
function showBanner(manual: boolean) {
  if (bannerEl) bannerEl.remove()

  bannerEl = document.createElement('div')
  bannerEl.innerHTML = `
    <div style="
      position: fixed;
      top: 0; left: 0; right: 0; z-index: 9999;
      background: #2563eb; color: #fff;
      padding: 16px 24px;
      text-align: center;
      font-size: 14px;
      font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
      box-shadow: 0 4px 6px rgba(0, 0, 0, 0.1);
      animation: chunk-slide-down 300ms ease;
    ">
      <style>
        @keyframes chunk-slide-down {
          from { transform: translateY(-100%); opacity: 0; }
          to { transform: translateY(0); opacity: 1; }
        }
        @keyframes chunk-spin {
          from { transform: rotate(0deg); }
          to { transform: rotate(360deg); }
        }
      </style>
      <div style="display: flex; align-items: center; justify-content: center; gap: 10px;">
        ${
          manual
            ? '<span>检测到页面内容已更新，请点击下方按钮立即刷新以加载最新版本。</span>'
            : `
        <svg style="animation: chunk-spin 1s linear infinite; width: 18px; height: 18px; flex-shrink: 0;" viewBox="0 0 24 24" fill="none">
          <circle cx="12" cy="12" r="10" stroke="rgba(255,255,255,0.3)" stroke-width="2.5"/>
          <path d="M12 2a10 10 0 0 1 10 10" stroke="#fff" stroke-width="2.5" stroke-linecap="round"/>
        </svg>
        <span style="flex-shrink: 0;">系统已更新，正在刷新页面加载最新版本...</span>
        `
        }
      </div>
      ${
        manual
          ? '<div style="margin-top: 12px;"><button type="button" id="chunk-manual-reload" style="border: 1px solid rgba(255,255,255,0.8); background: transparent; color: #fff; border-radius: 6px; padding: 6px 20px; font-size: 14px; cursor: pointer;">立即刷新</button></div>'
          : ''
      }
    </div>
  `

  const btn = bannerEl.querySelector<HTMLButtonElement>('#chunk-manual-reload')
  btn?.addEventListener('click', () => {
    hideBanner()
    // 用户主动点「立即刷新」= 接管后续流程。重置 isHandling，否则若本次
    // reload 因故没生效，isHandling 会永久为 true，之后所有真实 chunk 错误
    // 都只能走手动分支，自动刷新彻底失效。
    // 冷却时间戳不清：保留它可以避免「刷新 → 同样错误 → 悄悄自动刷 → 再失败」
    // 的静默死循环，当下一次真失败时仍会回到本按钮。
    isHandling = false
    try {
      forceReload()
    } catch {
      window.location.reload()
    }
  })

  document.body.appendChild(bannerEl)
}

function hideBanner() {
  if (!bannerEl) return
  bannerEl.remove()
  bannerEl = null
}

/**
 * 强制重新加载当前页面，绕过对旧 index.html 的缓存。
 *
 * 通过追加时间戳 query 参数走一次全新文档加载（新 cache key），让浏览器
 * 重新向服务端发起 index.html 请求，拿到本次构建的入口。
 * 用 replace 而非赋值 / href：刷新不产生额外历史记录，用户按返回键不会
 * 又回到旧版本。
 *
 * 导出供错误边界页 / 手动刷新按钮复用——所有「刷新」统一走这里，避免各处
 * 拼 URL 分叉。
 *
 * 同步函数，不做任何可能 reject 的异步操作：刷新是最后的逃生手段，
 * 它自己抛错 = 用户彻底出不来（曾因此卡在蓝条界面）。
 *
 * 注意：这只是前端尽力而为。真正要根治，服务端必须给 index.html 配
 * `Cache-Control: no-cache`，否则浏览器仍可能直接命中本地缓存。
 */
export function forceReload(): void {
  const url = new URL(window.location.href)
  url.searchParams.set('_kim', Date.now().toString())
  window.location.replace(url.toString())
}

/**
 * 检测是否为 chunk 加载失败的错误
 *
 * 只匹配"模块 / 脚本动态加载"层面的信号，避免把接口 fetch 失败、普通 JS
 * 运行时异常误判成部署更新问题而触发整页刷新。各浏览器措辞不同：
 * Chrome: "Failed to fetch dynamically imported module: <url>"
 * Safari/iOS WebView: "Importing a module script failed." / 模块解析类报错
 * webpack 产物: "Loading chunk N failed" / ChunkLoadError
 */
export function isChunkLoadError(error: Error): boolean {
  const msg = error.message || ''
  return (
    error.name === 'ChunkLoadError' ||
    // 必须显式提到「模块 / 脚本 / chunk」才判定为 chunk 失效。
    //
    // 历史上这里有个赏底 `/failed to fetch|chunk.*failed|loading chunk|not found/i`，
    // 把普通网络错误（`Failed to fetch`、`Network Error`）与任意带 `not found`
    // 的业务报错（如 `insufficient permission not found`）全部误判。企微浏览器
    // 弱网下接口 fetch 失败 → 误判为部署更新 → 自动刷新 + 追时间戳 →
    // 10s 内再次误判 → 转成「点击立即刷新」按钮 → 无论如何都是同一个版本，
    // 用户页面永远转圈卡死。去掉这个赏底，只保留精确的信号。
    /Failed to fetch dynamically imported module/i.test(msg) ||
    // Firefox：`error loading dynamically imported module: <url>`
    /error loading dynamically imported module/i.test(msg) ||
    /Importing a module script failed/i.test(msg) ||
    /Loading module script failed/i.test(msg) ||
    /Unable to preload CSS/i.test(msg) ||
    /Failed to resolve module specifier/i.test(msg) ||
    // webpack：`Loading chunk 3 failed.` / `Loading CSS chunk 3 failed.`
    // 分隔符兼容空格、`~`（vendors~main）、`-`、`/` 等 chunk 名常见字符
    /Loading (CSS )?chunk[\s\S]{0,80}?failed/i.test(msg) ||
    // Vite / Rollup 产物缺失
    /\.(js|css) not found/i.test(msg)
  )
}

/**
 * 处理 chunk 加载失败
 * 检测是否为 chunk 加载错误，若是则刷新页面
 *
 * @returns true 表示是 chunk 错误并已处理，false 表示不是 chunk 错误
 */
export function handleChunkLoadError(error: Error): boolean {
  if (!isChunkLoadError(error)) return false
  notifyChunkErrorListeners(error)

  const storage = safeStorage()
  const now = Date.now()
  // storage 不可用（隐私模式 / WKWebView 拒绝）时不做冷却判断：
  // 宁可不冷却，也不能因为读不到标记而卡住不刷新。
  const lastReload = storage?.getItem(STORAGE_KEY) ?? null
  const withinCooldown =
    lastReload != null && now - parseInt(lastReload, 10) < RELOAD_COOLDOWN

  // 冷却命中 / 已在处理中：不再静默等刷新，给用户一个可点击的手动刷新按钮，
  // 避免刷新未能逃出旧版本时反复失败、最终长时间白屏卡死。
  if (withinCooldown || isHandling) {
    console.warn('[ChunkHandler] 短时间内反复检测到 chunk 失败，请手动刷新')
    showBanner(true)
    return true
  }

  isHandling = true
  console.warn('[ChunkHandler] 检测到 chunk 加载失败，正在刷新页面...')
  storage?.setItem(STORAGE_KEY, now.toString())

  showBanner(false)

  // 延迟刷新，让用户看到提示。
  // try/catch 是必须的：forceReload 若抛错（URL 构造异常等），兜底裸 reload ——
  // 否则 banner 已挂上、刷新又没发生，用户永久卡在蓝条界面。
  setTimeout(() => {
    hideBanner()
    try {
      forceReload()
    } catch {
      window.location.reload()
    }
  }, 500)

  return true
}

/**
 * 初始化全局错误监听
 * 捕获未处理的 chunk 加载错误
 */
export function setupChunkErrorHandler() {
  // 捕获全局 Promise rejection
  window.addEventListener('unhandledrejection', (event) => {
    if (event.reason instanceof Error) {
      if (handleChunkLoadError(event.reason)) {
        event.preventDefault()
      }
    }
  })

  // 捕获全局错误。与上面不同，`error` 事件没有 preventDefault 的传统用法
  // （要阻止需在捕获阶段返回 true），这里只负责处理，不尝试阻止冒泡。
  window.addEventListener('error', (event) => {
    if (event.error instanceof Error) {
      handleChunkLoadError(event.error)
    }
  })

  // 清理过期的刷新时间戳。storage 不可用时跳过清理，不影响主流程。
  const storage = safeStorage()
  const lastReload = storage?.getItem(STORAGE_KEY)
  if (lastReload) {
    const elapsed = Date.now() - parseInt(lastReload, 10)
    if (elapsed > RELOAD_COOLDOWN) {
      storage?.removeItem(STORAGE_KEY)
    }
  }
}

export default {
  isChunkLoadError,
  handleChunkLoadError,
  setupChunkErrorHandler,
  forceReload,
}