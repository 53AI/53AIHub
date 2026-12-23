import { ThunderboltOutlined } from '@ant-design/icons'
import { SafeImage, SvgIcon } from '@km/shared-components-react'
import { eventBus } from '@km/shared-utils'
import { Avatar, Badge, Button, Menu, Skeleton, Tooltip, Typography } from 'antd'
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, Outlet, useLocation, useMatches, useNavigate } from 'react-router-dom'
import { MoreDropdown } from '@/components/MoreDropdown'
import { VERSION_MODULE } from '@/constants/enterprise'
import { EVENT_NAMES } from '@/constants/events'
import { NAVIGATION_TARGET, NAVIGATION_TYPE } from '@/constants/navigation'
import { DEFAULT_USER_AVATAR } from '@/constants/user'
import { SidebarContext } from '@/contexts/SidebarContext'
import { useBasicLayout } from '@/hooks/useBasicLayout'
import { useMultiAccountGuard } from '@/hooks/useMultiAccountGuard'
import { useResponsive } from '@/hooks/useResponsive'
import { t } from '@/locales'
import { safeRedirectPath } from '@/router'
import { recordingChannel } from '@/services/recording-channel'
import { wakeLockService } from '@/services/wake-lock'
import { useCognitionStore } from '@/stores/modules/cognition'
import { useEnterpriseStore, useIsRecordOnly, useIsSoftStyle } from '@/stores/modules/enterprise'
import { useNavigationStore } from '@/stores/modules/navigation'
import { useNotificationStore } from '@/stores/modules/notification'
import { useRecordingStore } from '@/stores/modules/recording'
import { navigateAgentShortcut, useShortcutsStore } from '@/stores/modules/shortcuts'
import { useUserStore } from '@/stores/modules/user'
import { api_host } from '@/utils/config'
import { checkPermission } from '@/utils/permission'
import { buildUrl } from '@/utils/router'
import { checkVersion } from '@/utils/version'
import { RecordingFlutterPanel } from '@/views/recording/components/flutter-panel/RecordingFlutterPanel'
import './layout.css'

// Lazy load heavy components
const Banner = lazy(() => import('@/components/Layout/Banner').then((m) => ({ default: m.Banner })))
const MessageCenter = lazy(() =>
  import('@/components/Layout/MessageCenter').then((m) => ({
    default: m.MessageCenter
  }))
)
const ProfilePopover = lazy(() =>
  import('@/components/Layout/ProfilePopover').then((m) => ({
    default: m.ProfilePopover
  }))
)

const ProfileModal = lazy(() => import('@/views/profile'))
const RecordingFloat = lazy(() =>
  import('@/components/RecordingFloat').then((m) => ({
    default: m.RecordingFloat
  }))
)

// 桌面端"主菜单是否收起"的持久化键：收起=1，展开=0
const SIDER_COLLAPSED_KEY = 'km:sider-collapsed'

export function Layout() {
  const location = useLocation()
  const matches = useMatches()
  const navigate = useNavigate()
  const siderRef = useRef<HTMLDivElement>(null)
  const mainRef = useRef<HTMLDivElement>(null)

  const [showSider, setShowSider] = useState(true)
  const [siderVisible, setSiderVisible] = useState(false)
  const [showProfile, setShowProfile] = useState(false)
  const [messageCenterReady, setMessageCenterReady] = useState(false)

  const userStore = useUserStore()
  const enterpriseStore = useEnterpriseStore()
  const navigationStore = useNavigationStore()
  const shortcutsStore = useShortcutsStore()
  const isSoftStyle = useIsSoftStyle()
  // 安心录模式（erhao.html 入口或企业配置）：软件风格布局 + 只展示安心录菜单
  const isRecordOnly = useIsRecordOnly()
  const { isMobile } = useResponsive()
  const { isInMobile } = useBasicLayout()
  const recordingConfig = useRecordingStore((s) => s.recordingConfig)
  // 认知模型待确认数：erhao.html 入口的侧边栏认知模型项需要展示红点
  // （轮询由 RecordingView 负责，record 模式下它常驻挂载）
  const cognitionPendingCount = useCognitionStore((s) => s.pendingCount)
  // 未读消息数：单一来源在 notification store，轮询由 App 统一启停
  const unreadCount = useNotificationStore((s) => s.unreadTotal)

  // 紧凑模式判断：软件模式 + 非移动端
  // 移动端一律不启用紧凑模式：视口宽度 < 768（isMobile）或 UA 判定为移动设备（isInMobile，覆盖横屏手机、平板等宽视口场景）
  const useCompactMode = isSoftStyle && !isMobile && !isInMobile

  // 多账号登录冲突检测
  useMultiAccountGuard()

  const activePath = location.pathname
  const hasKnowledge = navigationStore.hasKnowledge

  // Compute effective path for navigation matching
  // /chat with agent_id param should match /agent navigation
  const effectivePath = useMemo(() => {
    if (activePath === '/chat') {
      const searchParams = new URLSearchParams(location.search)
      if (searchParams.has('agent_id')) {
        return '/agent'
      }
    }
    if (activePath.startsWith('/library')) {
      return '/knowledge'
    }
    return activePath
  }, [activePath, location.search])

  // 当前是否位于 webview 路由，及其指向的外部 URL
  // 用于外部链接菜单项的 active 判定，避免点击后无高亮
  const currentWebviewUrl = useMemo(() => {
    if (location.pathname !== '/webview') return null
    return new URLSearchParams(location.search).get('url')
  }, [location.pathname, location.search])

  const shouldShowBanner = !isSoftStyle && matches.some((match) => (match.handle as any)?.banner)

  // Computed: show mine menu (including document, agent, skill, recording)
  // erhao.html 入口下不展示"我的"菜单
  const showMineMenu =
    !isRecordOnly &&
    userStore.is_login &&
    ((hasKnowledge && checkVersion(VERSION_MODULE.KNOWLEDGE_BASE)) ||
      checkVersion(VERSION_MODULE.AGENT))

  const showRecordingMenu =
    userStore.is_login &&
    checkVersion(VERSION_MODULE.RECORDING) &&
    recordingConfig?.enabled !== false

  // Computed: navigations with is_internal filter
  // erhao.html 入口：导航菜单全部隐藏，仅保留安心录入口
  const navigations = isRecordOnly
    ? []
    : navigationStore.navigations
        .filter((item) => +item.status)
        .filter((item) => (item.jump_path === '/knowledge' ? userStore.info.is_internal : true))
        // 软件模式下不展示首页
        .filter((item) => !(isSoftStyle && item.jump_path === '/index'))
        .filter((item) => item.jump_path !== '/___placeholder')

  // erhao.html 入口的"知识"项：与主入口同源——由导航接口驱动（名称 / 图标 / 可见性），
  // 过滤条件与主入口一致（status 启用 + 知识库仅内部用户可见）
  const knowledgeNav = isRecordOnly
    ? (navigationStore.navigations.find(
        (item) => +item.status && item.jump_path === '/knowledge' && userStore.info.is_internal
      ) ?? null)
    : null

  // 导航项 active 判定：
  // - 外部链接：通过当前 webview 路由 + url 参数匹配
  // - 普通路由：按 menu_path 前缀匹配
  const isNavItemActive = (item: Navigation.State): boolean => {
    if (item.type === NAVIGATION_TYPE.EXTERNAL) {
      return currentWebviewUrl === item.url
    }
    return effectivePath.startsWith(item.menu_path)
  }

  // Header Menu 的 selectedKeys：位于 webview 时，按 url 匹配回写到对应 nav 的 menu_path
  const menuSelectedKey = useMemo(() => {
    if (location.pathname === '/webview' && currentWebviewUrl) {
      const matched = navigations.find(
        (item) => item.type === NAVIGATION_TYPE.EXTERNAL && item.url === currentWebviewUrl
      )
      if (matched) return matched.menu_path
    }
    return effectivePath
  }, [currentWebviewUrl, effectivePath, navigations, location.pathname])

  // 快捷方式右键/更多菜单项（紧凑模式右键展开；非紧凑模式 hover 显示按钮）
  const shortcutMenuItems = useMemo(
    () => [
      { key: 'new-tab', icon: 'arrow-right-up', label: t('action.tab_open') },
      { key: 'remove', icon: 'delete-mode', label: t('shortcut.remove') }
    ],
    []
  )

  // Handle login success event
  const handleLoginSuccess = useCallback(() => {
    // 优先从 URL 的 ?redirect= 读取（PermissionGuard 写入），
    // 其次从 sessionStorage 读取（AuthBlocker 在应用内跳转拦截时写入），
    // 命中后跳回用户原本想访问的地址并清理 sessionStorage 防止重放。
    // URL 的 redirect 必须经 safeRedirectPath 校验为同源相对路径，
    // 防止恶意构造 ?redirect=https://evil.com 这类开放重定向攻击。
    const urlRedirect = safeRedirectPath(new URLSearchParams(location.search).get('redirect'))
    let storedRedirect: string | null = null
    try {
      storedRedirect = sessionStorage.getItem('login_redirect')
      if (storedRedirect) sessionStorage.removeItem('login_redirect')
    } catch {
      // sessionStorage 不可用时静默忽略
    }
    const redirect = urlRedirect || storedRedirect
    if (redirect) {
      navigate(redirect)
    }
    shortcutsStore.loadShortcuts()
    enterpriseStore.loadSaasInfo()
  }, [location.search, navigate])

  useEffect(() => {
    eventBus.on(EVENT_NAMES.LOGIN_SUCCESS, handleLoginSuccess)
    return () => {
      eventBus.off(EVENT_NAMES.LOGIN_SUCCESS, handleLoginSuccess)
    }
  }, [handleLoginSuccess])

  // 未读统计轮询已收敛到 notification store（App 层登录后常驻），此处不再自建定时器

  // Initial load
  useEffect(() => {
    shortcutsStore.loadShortcuts()
    // Delay load message center
    setTimeout(() => setMessageCenterReady(true), 1000)
  }, [])

  // Load recording config when user is logged in
  useEffect(() => {
    if (userStore.is_login) {
      useRecordingStore.getState().loadConfig()
    }
  }, [userStore.is_login])

  // Initialize recording channel listeners
  useEffect(() => {
    const { _initChannelListeners, fetchActive, _setBlockedByOtherTab } =
      useRecordingStore.getState()
    _initChannelListeners()

    // Check if another tab is recording before fetching active state
    recordingChannel.checkOtherTabRecording().then(({ busy }) => {
      if (busy) {
        _setBlockedByOtherTab(true)
        // Don't call fetchActive() - another tab is recording
      } else {
        fetchActive() // Check for active/interrupted recording on page load
      }
    })

    // Wake Lock visibility change handler
    const handleVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        wakeLockService.handleVisibilityChange()
      }
    }
    document.addEventListener('visibilitychange', handleVisibilityChange)

    // Network state listeners
    const handleOnline = () => {
      useRecordingStore.getState()._setNetworkOffline(false)
    }
    const handleOffline = () => {
      useRecordingStore.getState()._setNetworkOffline(true)
    }
    window.addEventListener('online', handleOnline)
    window.addEventListener('offline', handleOffline)

    // Wake Lock release callback
    const unsubWakeLock = wakeLockService.onReleased(() => {
      useRecordingStore.getState()._onWakeLockReleased()
    })

    // Page unload handler - handle recording state when user leaves
    const handleBeforeUnload = (e: BeforeUnloadEvent) => {
      const state = useRecordingStore.getState()
      const jobId = state.jobId
      const token = userStore.info.access_token

      if (!jobId || !token) return

      // Check if other pages have beforeunload protection (e.g., editing pages)
      // If so, silently interrupt without showing our own prompt
      const hasOtherProtection = (window as any).__hasBeforeUnloadProtection__

      // Only handle recording state (paused state can be recovered after refresh)
      if (state.status === 'recording') {
        // 触发 requestData() 尝试保存当前 segment 到 IDB
        const bridge = state._bridge
        if (bridge && (bridge as any).mediaRecorder?.state === 'recording') {
          try {
            ;(bridge as any).mediaRecorder.requestData()
          } catch {
            // 忽略错误
          }
        }

        // Recording: call interrupt to mark as interrupted (user can recover later)
        fetch(`${api_host}/api/recordings/${jobId}/state`, {
          method: 'PATCH',
          headers: {
            'Content-Type': 'application/json',
            Authorization: `Bearer ${token}`
          },
          body: JSON.stringify({ action: 'interrupt' }),
          keepalive: true
        }).catch(() => {
          // Ignore errors during page unload
        })

        // If other pages have protection, don't show our prompt (silently interrupt)
        if (hasOtherProtection) return

        e.preventDefault()
        e.returnValue = '录音正在进行中，离开将中断录音，确定要离开吗？'
        return e.returnValue
      }
    }
    window.addEventListener('beforeunload', handleBeforeUnload)

    return () => {
      document.removeEventListener('visibilitychange', handleVisibilityChange)
      window.removeEventListener('online', handleOnline)
      window.removeEventListener('offline', handleOffline)
      window.removeEventListener('beforeunload', handleBeforeUnload)
      unsubWakeLock()
    }
  }, [])

  // Handle sider visibility based on screen size
  // 只在端切换时跑：移动端把 showSider 归位成 false（移动端不靠它控制折叠，
  // 抽屉走 siderVisible）；桌面端在软风格下恢复展开，非软风格沿用已持久化的
  // 折叠状态，不强制改写，避免把用户收起过的选择推回去。
  useEffect(() => {
    if (isMobile) {
      setShowSider(false)
      setSiderVisible(false)
      return
    }
    // 桌面端：软风格下恢复展开；非软风格沿用已持久化的折叠状态，不强制改写
    if (isSoftStyle) setShowSider(true)
  }, [isSoftStyle, isMobile])

  // Click outside to close sidebar
  useEffect(() => {
    const handleClickOutside = (e: MouseEvent) => {
      // Mobile: close when clicking outside expanded sidebar
      if (isMobile && siderVisible) {
        if (siderRef.current && !siderRef.current.contains(e.target as Node)) {
          setSiderVisible(false)
        }
      }
      // Desktop: close hover-expanded sidebar when clicking outside
      if (!isMobile && !showSider && siderVisible) {
        if (siderRef.current && !siderRef.current.contains(e.target as Node)) {
          setSiderVisible(false)
        }
      }
    }
    document.addEventListener('mousedown', handleClickOutside)
    return () => document.removeEventListener('mousedown', handleClickOutside)
  }, [isMobile, showSider, siderVisible])

  // Close profile on route change
  useEffect(() => {
    setShowProfile(false)
  }, [location.pathname])

  const handleSiderVisibility = useCallback(
    (visible: boolean) => {
      if (isMobile && !visible) return
      if (!showSider) setSiderVisible(visible)
    },
    [isMobile, showSider]
  )

  // 端分流：移动端抽屉只切 siderVisible，任何风格下都不该改动 showSider，
  // 否则上面"按屏幕尺寸"的 effect 与这里会互相推状态，表现为按钮闪烁、点了没反应。
  const handleToggle = useCallback(() => {
    if (isMobile) {
      setSiderVisible(!siderVisible)
      return
    }
    setShowSider(!showSider)
    if (showSider) setSiderVisible(false)
  }, [isMobile, showSider, siderVisible])

  // 桌面端侧栏折叠持久化：否则每次重载都回到 showSider=true，用户收起过的选择丢失。
  useEffect(() => {
    try {
      const saved = window.localStorage.getItem(SIDER_COLLAPSED_KEY)
      if (saved !== null) setShowSider(saved !== '1')
    } catch {
      // localStorage 不可用（隐私模式 / 被禁用）时保持默认
    }
  }, [])

  useEffect(() => {
    // 移动端不落盘：移动端的 showSider 只是内部占位，写进去会污染桌面端状态
    if (isMobile) return
    try {
      window.localStorage.setItem(SIDER_COLLAPSED_KEY, showSider ? '0' : '1')
    } catch {
      // 同上，忽略持久化失败
    }
  }, [showSider, isMobile])

  // 移动端抽屉的显式打开入口（供页面里的 ExpandSidebarButton 使用）
  const openMobileSider = useCallback(() => setSiderVisible(true), [])

  const handleLogin = async () => {
    await checkPermission()
  }

  const handleProfile = () => {
    setShowProfile(true)
    if (isMobile) setSiderVisible(false)
  }

  const handleNavigationClick = (item: Navigation.State) => {
    if (item.type === NAVIGATION_TYPE.EXTERNAL) {
      if (item.target === NAVIGATION_TARGET.BLANK) {
        // 外部链接 - 新窗口打开
        window.open(item.url, '_blank')
      } else {
        // 外部链接 - 当前窗口：走 webview 路由，保持 SPA 内导航（参考 layout.vue：内部跳转走 /webview）
        navigate(`/webview?url=${encodeURIComponent(item.url)}`)
      }
    } else if (item.target === NAVIGATION_TARGET.BLANK) {
      window.open(item.url, '_blank')
    }
  }

  const getIconColor = (bool: boolean) => (bool ? '#2563EB' : '#979799')
  const getBlockColor = (bool: boolean) => (bool ? 'bg-[#E7EFFB] text-[#2563EB]' : 'text-[#979799]')

  // 导航项布局：移动端抽屉内 icon 与文字横排展示；桌面端保持图标在上、文字在下
  const navItemClass = `py-2 rounded-lg flex cursor-pointer hover:bg-[#EBF1FF] ${
    isMobile ? 'items-center gap-2 px-2' : 'flex-col items-center gap-1'
  }`
  // 导航项文字：移动端横排时用常规字号，桌面端保持小字号
  const navItemLabelClass = isMobile ? 'text-sm truncate' : 'text-[10px] truncate'

  const handleShortcutClick = async (shortcut: any) => {
    if (isMobile) setSiderVisible(false)

    // ai_link 类型直接打开链接
    if (shortcut.type === 'ai_link') {
      window.open(shortcut.url, '_blank')
      return
    }

    // 非 agent 类型使用原有路由逻辑
    if (shortcut.type !== 'agent') {
      const routePath = shortcutsStore.getShortcutRoute(shortcut)
      window.open(routePath, '_blank')
      return
    }

    // agent 类型使用统一的跳转逻辑
    await navigateAgentShortcut({
      agentId: shortcut.related_id,
      isSoftStyle,
      navigate
    })
  }

  const handleShortcutCommand = async (command: string, shortcut: any) => {
    if (command === 'new-tab') {
      // "新标签页打开"必须开新窗口，因此绕开 navigateAgentShortcut（软件模式下会走内部 navigate）
      // ai_link 类型直接打开链接
      if (shortcut.type === 'ai_link') {
        window.open(shortcut.url, '_blank')
        return
      }

      // agent 类型根据模式选择路径，但都用 window.open
      if (shortcut.type === 'agent') {
        const path = isSoftStyle
          ? `/agent/agent?agent_id=${shortcut.related_id}`
          : `/chat?agent_id=${shortcut.related_id}`
        window.open(path, '_blank')
        return
      }

      // 其他类型使用原有路由逻辑
      const routePath = shortcutsStore.getShortcutRoute(shortcut)
      window.open(routePath, '_blank')
    } else if (command === 'remove') {
      try {
        await shortcutsStore.removeShortcut(shortcut.type, shortcut.related_id)
        // message success handled in store
      } catch (_error) {
        // message error handled in store
      }
    }
  }

  // Website style header
  if (!isSoftStyle) {
    return (
      <div className="h-full flex flex-col relative">
        <header className="flex-none h-[70px] border-b sticky top-0 z-10 nav-bg">
          <div className="flex items-center justify-between h-full w-11/12 lg:w-4/5 max-w-[1200px] mx-auto">
            <div className="flex-1 flex items-center gap-2 overflow-hidden relative">
              <a href={buildUrl('/')} className="flex flex-none items-center gap-2 overflow-hidden">
                <SafeImage
                  kind="space"
                  src={enterpriseStore.logo}
                  title={enterpriseStore.display_name}
                  className="max-w-[180px] max-h-8 rounded"
                  alt={enterpriseStore.display_name}
                />
              </a>
              <div className="flex-1 w-0 menu overflow-hidden">
                <Suspense fallback={<Skeleton.Input active size="small" />}>
                  <Menu
                    mode="horizontal"
                    selectedKeys={[menuSelectedKey]}
                    className="header-nav border-none bg-transparent"
                    items={[
                      ...navigations.map((item) => ({
                        key: item.menu_path,
                        label: item.name,
                        onClick: () => {
                          // 外部链接或新窗口打开都走统一处理；其它才用 SPA 导航
                          if (
                            item.type === NAVIGATION_TYPE.EXTERNAL ||
                            item.target === NAVIGATION_TARGET.BLANK
                          ) {
                            handleNavigationClick(item)
                          } else {
                            navigate(item.jump_path)
                          }
                        }
                      })),
                      ...(showMineMenu
                        ? [
                            {
                              key: '/mine',
                              label: t('module.mine'),
                              onClick: () => navigate('/mine')
                            }
                          ]
                        : [])
                    ]}
                  />
                </Suspense>
              </div>
            </div>

            <div className="flex items-center gap-2">
              {userStore.is_login ? (
                <Suspense fallback={<Avatar size={26} />}>
                  <ProfilePopover onProfile={handleProfile}>
                    <div className="flex items-center gap-1.5 cursor-pointer max-md:hidden">
                      <SafeImage
                        src={userStore.info.avatar || ''}
                        round={13}
                        fallback={DEFAULT_USER_AVATAR}
                        className="size-[26px] object-cover"
                      />
                    </div>
                  </ProfilePopover>
                </Suspense>
              ) : (
                <Button type="primary" onClick={handleLogin}>
                  {t('action.login')}
                </Button>
              )}
            </div>
          </div>
        </header>

        <main ref={mainRef} className="flex-1 relative overflow-y-auto flex flex-col">
          {/* Banner */}
          {shouldShowBanner && (
            <Suspense fallback={null}>
              <Banner />
            </Suspense>
          )}
          <Outlet />
        </main>

        {/* Profile modal */}
        <Suspense fallback={null}>
          <ProfileModal open={showProfile} onClose={() => setShowProfile(false)} />
        </Suspense>
      </div>
    )
  }

  // Software style layout (sidebar)
  const sidebarContextValue = {
    showSider,
    siderVisible,
    isMobile,
    handleToggle,
    openMobileSider
  }

  return (
    <SidebarContext.Provider value={sidebarContextValue}>
      <div
        className={`h-full flex relative flex-row ${isRecordOnly ? 'bg-[#F7F8FA]' : 'bg-[#fff]'}`}
      >
        {/* Hover trigger area */}
        {!useCompactMode && !showSider && !siderVisible && !isMobile && (
          <div
            className="w-4 h-full absolute -left-2 top-0 z-[10] hover:bg-gray-100/50 transition-colors"
            onMouseEnter={() => handleSiderVisibility(true)}
          />
        )}

        {/* Mobile overlay */}
        {isMobile && siderVisible && (
          <div
            className="fixed top-0 left-0 w-full h-full z-[101] bg-black/60"
            onClick={handleToggle}
          />
        )}

        {/* Sidebar */}
        <div
          ref={siderRef}
          className={`flex-none flex flex-col transition-all duration-300 ease-linear overflow-hidden ${
            useCompactMode ? 'w-[64px]' : 'w-[240px]'
          } ${isRecordOnly ? '' : 'border-r bg-white'} ${
            isMobile
              ? 'fixed top-0 bottom-0 z-[200] bg-white'
              : useCompactMode
                ? 'relative z-[10]'
                : 'absolute top-0 bottom-0 left-0 z-[200]'
          } ${
            useCompactMode
              ? ''
              : showSider
                ? ''
                : siderVisible
                  ? 'shadow-xl'
                  : '-translate-x-full -ml-2'
          }`}
          onMouseLeave={() => !useCompactMode && !isMobile && handleSiderVisibility(false)}
        >
          {useCompactMode ? (
            <div className="pt-4 pb-2 flex justify-center">
              <Tooltip title={enterpriseStore.display_name} placement="right">
                <SafeImage
                  kind="space"
                  className="w-8 h-8 rounded"
                  src={enterpriseStore.ico}
                  alt={enterpriseStore.display_name}
                />
              </Tooltip>
            </div>
          ) : (
            <div className="px-3 py-4 flex items-center justify-between">
              <h1
                className="flex items-center gap-2 overflow-hidden"
                title={enterpriseStore.display_name}
              >
                <SafeImage
                  kind="space"
                  className="max-w-[180px] max-h-8 rounded"
                  src={enterpriseStore.logo}
                  alt={enterpriseStore.display_name}
                />
              </h1>
              <div className="size-6 flex-center cursor-pointer" onClick={handleToggle}>
                <SvgIcon name={showSider ? 'left-bar' : 'right-bar'} />
              </div>
            </div>
          )}

          <div
            className={`flex-1 overflow-y-auto flex flex-col justify-between ${useCompactMode ? '' : 'px-3'}`}
          >
            <div>
              {/* Navigation menu */}
              <div className={`flex flex-col gap-1 py-3 ${useCompactMode ? 'px-2' : ''}`}>
                {navigations.map((item) => {
                  // 外部链接 - SELF：用 webview 路由（SPA 内 iframe 形式打开，避免整页刷新）
                  if (
                    item.type === NAVIGATION_TYPE.EXTERNAL &&
                    item.target === NAVIGATION_TARGET.SELF
                  ) {
                    return (
                      <div
                        key={item.navigation_id}
                        role="button"
                        onClick={() => {
                          isMobile && setSiderVisible(false)
                          handleNavigationClick(item)
                        }}
                        className={`${navItemClass} ${getBlockColor(isNavItemActive(item))}`}
                      >
                        <div className={`size-5 flex-center overflow-hidden`}>
                          <SafeImage
                            className="w-5 h-5 -translate-y-16"
                            src={item.icon}
                            alt={item.name}
                            style={{
                              filter: `drop-shadow(${getIconColor(isNavItemActive(item))} 0 64px)`
                            }}
                          />
                        </div>
                        <p className={navItemLabelClass}>{item.name}</p>
                      </div>
                    )
                  }

                  // External link that opens in new tab (BLANK)
                  if (item.type === NAVIGATION_TYPE.EXTERNAL) {
                    return (
                      <a
                        key={item.navigation_id}
                        href={item.jump_path}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={`${navItemClass} ${getBlockColor(isNavItemActive(item))}`}
                      >
                        <div className={`size-5 flex-center overflow-hidden`}>
                          <SafeImage
                            className="w-5 h-5 -translate-y-16"
                            src={item.icon}
                            alt={item.name}
                            style={{
                              filter: `drop-shadow(${getIconColor(isNavItemActive(item))} 0 64px)`
                            }}
                          />
                        </div>
                        <p className={navItemLabelClass}>{item.name}</p>
                      </a>
                    )
                  }

                  // Router link
                  return (
                    <Link
                      key={item.navigation_id}
                      to={item.jump_path}
                      target={item.target === NAVIGATION_TARGET.BLANK ? '_blank' : '_self'}
                      onClick={(e) => {
                        isMobile && setSiderVisible(false)
                        // 如果当前路径已经匹配，强制刷新页面状态
                        if (activePath === item.jump_path) {
                          e.preventDefault()
                          // 触发路由重置事件
                          window.dispatchEvent(
                            new CustomEvent('reset-route-state', {
                              detail: { path: item.jump_path }
                            })
                          )
                          navigate(item.jump_path, { replace: true })
                        }
                      }}
                      className={`${navItemClass} relative group ${getBlockColor(effectivePath.startsWith(item.menu_path))}`}
                    >
                      <div className={`size-5 flex-center overflow-hidden`}>
                        <SafeImage
                          className="w-5 h-5 -translate-y-16"
                          src={item.icon}
                          alt={item.name}
                          style={{
                            filter: `drop-shadow(${getIconColor(effectivePath.startsWith(item.menu_path))} 0 64px)`
                          }}
                        />
                      </div>
                      <p className={navItemLabelClass}>{item.name}</p>
                    </Link>
                  )
                })}

                {/* Recording menu：erhao.html 入口下展开为安心录子页面
                    （经营/认知/记忆/关系/知识），其余入口保持单条安心录菜单 */}
                {showRecordingMenu &&
                  (isRecordOnly ? (
                    <>
                      {/* 经营：默认查看第一个文件（索引路由自动跳到第一个文件预览） */}
                      <Link
                        to="/recording"
                        onClick={() => {
                          isMobile && setSiderVisible(false)
                        }}
                        className={`${navItemClass} ${getBlockColor(
                          effectivePath === '/recording' ||
                            effectivePath.startsWith('/recording/preview')
                        )}`}
                      >
                        <div className="size-5 flex-center">
                          <SvgIcon name="business" size="20" />
                        </div>
                        <p className={navItemLabelClass}>现场</p>
                      </Link>
                      {/* 关系 */}
                      <Link
                        to="/recording/relations"
                        onClick={() => {
                          isMobile && setSiderVisible(false)
                        }}
                        className={`${navItemClass} ${getBlockColor(
                          effectivePath.startsWith('/recording/relations')
                        )}`}
                      >
                        <div className="size-5 flex-center">
                          <SvgIcon name="relation" size="20" />
                        </div>
                        <p className={navItemLabelClass}>关系</p>
                      </Link>
                      {/* 行动：与 RecordingFileSidebar.tsx 的左栏入口保持同步
                          （非 isRecordOnly 时由左栏渲染，这里不重复） */}
                      <Link
                        to="/recording/action"
                        onClick={() => {
                          isMobile && setSiderVisible(false)
                        }}
                        className={`${navItemClass} ${getBlockColor(
                          effectivePath.startsWith('/recording/action')
                        )}`}
                      >
                        <div className="size-5 flex-center">
                          <ThunderboltOutlined style={{ fontSize: 20 }} />
                        </div>
                        <p className={navItemLabelClass}>行动</p>
                      </Link>
                      {/* 记忆（原经营记忆首页） */}
                      <Link
                        to="/recording/memory"
                        onClick={() => {
                          isMobile && setSiderVisible(false)
                        }}
                        className={`${navItemClass} ${getBlockColor(
                          effectivePath === '/recording/memory'
                        )}`}
                      >
                        <div className="size-5 flex-center">
                          <SvgIcon name="memory" size="20" />
                        </div>
                        <p className={navItemLabelClass}>记忆</p>
                      </Link>
                      {/* 认知（认知模型） */}
                      <Link
                        to="/recording/cognition"
                        onClick={() => {
                          isMobile && setSiderVisible(false)
                        }}
                        className={`${navItemClass} ${getBlockColor(
                          effectivePath.startsWith('/recording/cognition')
                        )}`}
                      >
                        <div className="size-5 flex-center relative">
                          <SvgIcon name="cognition" size="20" />
                          {cognitionPendingCount > 0 && (
                            <span className="absolute -top-1 -right-1.5 inline-flex h-[14px] min-w-[14px] items-center justify-center rounded-full bg-[#FF4D4F] px-[3px] text-[9px] font-medium leading-none text-white">
                              {cognitionPendingCount > 99 ? '99+' : cognitionPendingCount}
                            </span>
                          )}
                        </div>
                        <p className={navItemLabelClass}>认知</p>
                      </Link>
                      {/* 知识（原知识库）：与主入口同源，名称 / 图标 / 可见性由导航接口驱动 */}
                      {knowledgeNav && (
                        <Link
                          to="/knowledge"
                          onClick={() => {
                            isMobile && setSiderVisible(false)
                          }}
                          className={`${navItemClass} ${getBlockColor(
                            effectivePath.startsWith(knowledgeNav.menu_path)
                          )}`}
                        >
                          <div className="size-5 flex-center overflow-hidden">
                            <SafeImage
                              className="w-5 h-5 -translate-y-16"
                              src={knowledgeNav.icon}
                              alt={knowledgeNav.name}
                              style={{
                                filter: `drop-shadow(${getIconColor(
                                  effectivePath.startsWith(knowledgeNav.menu_path)
                                )} 0 64px)`
                              }}
                            />
                          </div>
                          <p className={navItemLabelClass}>{knowledgeNav.name}</p>
                        </Link>
                      )}
                    </>
                  ) : (
                    <Link
                      to="/recording"
                      onClick={() => {
                        isMobile && setSiderVisible(false)
                      }}
                      className={`${navItemClass} ${getBlockColor(effectivePath.startsWith('/recording'))}`}
                    >
                      <div className="size-5 flex-center">
                        <SvgIcon name="voice-one" size="20" />
                      </div>
                      <p className={navItemLabelClass}>{t('module.recording')}</p>
                    </Link>
                  ))}

                {/* Mine menu */}
                {showMineMenu && (
                  <Link
                    to="/mine"
                    onClick={(e) => {
                      isMobile && setSiderVisible(false)
                    }}
                    className={`${navItemClass} ${getBlockColor(effectivePath.startsWith('/mine'))}`}
                  >
                    <div className={`size-5 flex-center`}>
                      <SvgIcon name="member" size="18" />
                    </div>
                    <p className={navItemLabelClass}>{t('module.mine')}</p>
                  </Link>
                )}
              </div>
            </div>

            {/* Shortcuts（erhao.html 入口隐藏） */}
            {!isRecordOnly && shortcutsStore.shortcuts.length > 0 && (
              <div className="py-3 flex flex-col gap-1">
                {!useCompactMode && (
                  <div className="h-7 px-2 flex items-center text-sm text-[#9A9A9A]">
                    {t('shortcut.title')}
                  </div>
                )}
                {shortcutsStore.shortcuts.map((shortcut) => (
                  <Tooltip
                    key={shortcut.id}
                    title={useCompactMode ? shortcut.name : ''}
                    placement="right"
                    getPopupContainer={() => document.body}
                  >
                    <div
                      className={`h-9 flex items-center rounded cursor-pointer hover:bg-[#EBF1FF] group relative ${useCompactMode ? 'px-2 justify-center mx-2' : 'px-2 gap-2'}`}
                      onClick={() => handleShortcutClick(shortcut)}
                    >
                      {shortcut.type === 'space_wiki' ? (
                        <div className="size-5 rounded bg-[#E6EEFF] flex items-center justify-center text-theme flex-none">
                          <SvgIcon name="database-k" />
                        </div>
                      ) : (
                        <SafeImage
                          src={shortcut.logo}
                          className="size-5 rounded flex-center"
                          alt={shortcut.name}
                        />
                      )}
                      {!useCompactMode && (
                        <p className="flex-1 text-sm text-[#1D1E1F] truncate">{shortcut.name}</p>
                      )}
                      {/* 紧凑模式：右键整行弹出菜单；非紧凑模式：hover 显示"更多"按钮 */}
                      <MoreDropdown
                        placement="bottomLeft"
                        items={shortcutMenuItems}
                        onCommand={(key) => handleShortcutCommand(key as string, shortcut)}
                        {...(useCompactMode
                          ? {
                              trigger: ['contextMenu'] as const,
                              tooltip: '',
                              triggerElement: <span className="absolute inset-0" />
                            }
                          : {
                              size: '20px',
                              icon: 'more-h',
                              iconSize: 16,
                              backgroundColor: '#EDEEF0',
                              triggerClassName:
                                'size-5 items-center justify-center group-hover:flex hidden'
                            })}
                      />
                    </div>
                  </Tooltip>
                ))}
              </div>
            )}
          </div>

          {/* User section */}
          <div
            className={`flex-none flex items-center gap-1 relative ${useCompactMode ? 'p-2 flex-col' : 'p-4'}`}
          >
            <div className="absolute top-0 left-2 right-2" />

            {userStore.is_login ? (
              <>
                <Suspense fallback={<Avatar size={useCompactMode ? 32 : 34} />}>
                  <ProfilePopover
                    placement={useCompactMode ? 'rightTop' : 'bottomLeft'}
                    onProfile={handleProfile}
                    unreadCount={unreadCount}
                    showMessageCenter={useCompactMode && hasKnowledge}
                  >
                    <Tooltip title="" placement="right" getPopupContainer={() => document.body}>
                      <div
                        className={`flex items-center cursor-pointer ${useCompactMode ? 'flex-col gap-1' : 'flex-1  gap-2'}`}
                      >
                        <div className={useCompactMode ? 'relative' : ''}>
                          {/* 紧凑模式下在头像右上角显示红点 */}
                          <Badge dot={useCompactMode && unreadCount > 0 && hasKnowledge}>
                            <SafeImage
                              src={userStore.info.avatar || ''}
                              round={(useCompactMode ? 32 : 34) / 2}
                              fallback={DEFAULT_USER_AVATAR}
                              className={
                                useCompactMode
                                  ? 'border border-white size-8 object-cover'
                                  : 'border border-white size-[34px] object-cover'
                              }
                            />
                          </Badge>
                        </div>
                        {useCompactMode ? (
                          <div className="text-xs text-[#1D1E1F] truncate max-w-[50px] text-center">
                            {userStore.info.nickname || userStore.info.username}
                          </div>
                        ) : (
                          <div className="flex-1 overflow-hidden">
                            <Typography.Text
                              ellipsis={{
                                tooltip: userStore.info.nickname || userStore.info.username
                              }}
                              className="!block text-sm font-medium text-[#1D1E1F]"
                            >
                              {userStore.info.nickname || userStore.info.username}
                            </Typography.Text>
                            <div className="text-xs text-[#999999] truncate">
                              {enterpriseStore.display_name}
                            </div>
                          </div>
                        )}
                      </div>
                    </Tooltip>
                  </ProfilePopover>
                </Suspense>
              </>
            ) : (
              <Tooltip
                title={useCompactMode ? t('action.login') : ''}
                placement="right"
                getPopupContainer={() => document.body}
              >
                <SafeImage
                  src=""
                  round={(useCompactMode ? 32 : 34) / 2}
                  fallback={DEFAULT_USER_AVATAR}
                  className={
                    useCompactMode
                      ? 'cursor-pointer size-8 object-cover'
                      : 'cursor-pointer size-[34px] object-cover'
                  }
                  onClick={handleLogin}
                />
              </Tooltip>
            )}

            {/* Message Center - 只在非紧凑模式下显示 */}
            {!useCompactMode && userStore.is_login && hasKnowledge && messageCenterReady && (
              <Suspense fallback={null}>
                <MessageCenter />
              </Suspense>
            )}
          </div>
        </div>

        {/* Main content */}
        <main
          ref={mainRef}
          className={`min-w-0 flex-1 relative overflow-y-auto flex flex-col transition-all duration-300 ${isRecordOnly ? `${isMobile ? '' : 'm-2'} rounded-xl` : ''}`}
          style={{
            marginLeft: useCompactMode ? '0' : showSider ? '240px' : '0'
          }}
        >
          {/* erhao.html 入口下导航为空、无"我的"菜单，但仍需渲染子路由 */}
          {isRecordOnly || navigations.length > 0 || showMineMenu ? <Outlet /> : null}
        </main>

        {/* 安心录右侧 Flutter Web 面板（375px）：与 main 平级挂在最右侧，
            记忆 / 认知 / 关系的「查看」「创建」入口加载 Flutter Web 页面。
            面板状态全局（useRecordingFlutterPanel），关闭时零占位，
            非录音页面不受影响。 */}
        <RecordingFlutterPanel />

        {/* Profile modal */}
        <Suspense fallback={null}>
          <ProfileModal open={showProfile} onClose={() => setShowProfile(false)} />
        </Suspense>

        {/* Recording Float - global recording status indicator */}
        <Suspense fallback={null}>
          <RecordingFloat />
        </Suspense>
      </div>
    </SidebarContext.Provider>
  )
}
