import { ReactNode, useCallback, useEffect, useState } from "react";
import { SvgIcon } from "@km/shared-components-react";
import { useResponsive } from "@/hooks/useResponsive";

export interface ResponsiveSidebarContextValue {
  /** 移动端选择完内容后调用，用于关闭侧边栏（桌面端调用无副作用） */
  close: () => void;
}

interface ResponsiveSidebarProps {
  /**
   * 侧边栏内容。传入函数时会把 close 作为参数下发，
   * 供列表项点击后自动收起（移动端）。
   */
  children: ReactNode | ((ctx: ResponsiveSidebarContextValue) => ReactNode);
  /** 桌面端侧边栏宽度，默认 280px，同时作为移动端抽屉宽度 */
  width?: number;
  /** 附加到侧边栏容器上的 className（背景色、边框等） */
  className?: string;
  /** PC 端是否折叠（受控）。不传则由组件内部管理 */
  collapsed?: boolean;
  /** PC 端初始折叠状态（非受控），默认 false */
  defaultCollapsed?: boolean;
  /** 折叠状态变化回调（受控/非受控都会触发） */
  onCollapsedChange?: (collapsed: boolean) => void;
}

/**
 * 通用侧边栏容器：
 * - 桌面端：正常参与 flex 布局，固定宽度
 * - 移动端（<768px）：抽屉化，默认隐藏，由左侧边缘中间的切换按钮触发覆盖式滑出
 */
export function ResponsiveSidebar({
  children,
  width = 280,
  className = "",
  collapsed: collapsedProp,
  defaultCollapsed = false,
  onCollapsedChange,
}: ResponsiveSidebarProps) {
  const { isMobile } = useResponsive();
  // open：移动端抽屉开合；collapsedInternal：PC 端内嵌折叠。两端状态独立，切端各自复位
  const [open, setOpen] = useState(false);
  const [collapsedInternal, setCollapsedInternal] = useState(defaultCollapsed);
  const isCollapsed = collapsedProp !== undefined ? collapsedProp : collapsedInternal;

  const setCollapsed = useCallback(
    (value: boolean) => {
      if (collapsedProp === undefined) setCollapsedInternal(value);
      onCollapsedChange?.(value);
    },
    [collapsedProp, onCollapsedChange],
  );

  // 移动端抽屉宽度不超过视口的 85%，避免桌面端拖宽（如 480px）后在手机上溢出屏幕。
  // PC 端宽度由折叠态决定：收起时为 0，让内容区 flex-1 撑满。
  const mobileWidth =
    typeof window !== "undefined"
      ? Math.min(width, Math.floor(window.innerWidth * 0.85))
      : width;
  const effectiveWidth = isMobile ? mobileWidth : isCollapsed ? 0 : width;

  const close = useCallback(() => setOpen(false), []);
  const toggle = useCallback(() => setOpen((v) => !v), []);
  const toggleCollapsed = useCallback(
    () => setCollapsed(!isCollapsed),
    [isCollapsed, setCollapsed],
  );

  // 切端复位：回 PC 关掉移动端抽屉；进移动端复位 PC 折叠（折叠只对 PC 有意义）
  useEffect(() => {
    if (!isMobile) setOpen(false);
    else setCollapsedInternal(false);
  }, [isMobile]);

  const ctx: ResponsiveSidebarContextValue = { close };

  // aside 始终按完整宽度排版：PC 端折叠动画期间宽度固定为 width，由外层裁剪窗口
  // 从 width→0 逐渐裁掉，而不是让 aside 自身收缩（后者会把内容逐帧挤成竖排）。
  // 移动端 aside 是 fixed 抽屉，宽度取 mobileWidth，由自身的 transform 控制滑入滑出。
  const sidebarClassName = [
    "h-full shrink-0 flex flex-col overflow-y-auto",
    className,
    "md:translate-x-0",
    "max-md:fixed max-md:inset-y-0 max-md:left-0 max-md:z-[100] max-md:shadow-2xl",
    "max-md:transition-transform max-md:duration-300 max-md:ease-in-out",
    open ? "max-md:translate-x-0" : "max-md:-translate-x-full",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <>
      {/* 外层 wrapper：PC 端承载 width→0 的宽度过渡，驱动右侧内容区 flex-1 撑满。
          移动端宽度归 0 不占位（aside 为 fixed，脱离文档流）。 */}
      <div
        className="relative h-full shrink-0 md:z-50 md:transition-[width] md:duration-300 md:ease-in-out"
        style={{ width: isMobile ? 0 : effectiveWidth }}
      >
        {/* PC 裁剪窗口：宽度跟随 wrapper（100%），overflow-hidden 把固定宽度的 aside
            裁掉而非挤压；移动端不裁剪，抽屉由 aside 自身 transform 控制。 */}
        <div
          className="h-full md:overflow-hidden"
          style={{ width: isMobile ? 0 : "100%" }}
        >
          <aside
            className={sidebarClassName}
            style={{ width: isMobile ? mobileWidth : width }}
          >
            {typeof children === "function" ? children(ctx) : children}
          </aside>
        </div>

        {/* PC 端折叠把手：贴 aside 右边缘，收起后停在内容区左边缘。
            放在裁剪窗口之外，避免被 overflow-hidden 裁掉。
            显示与否统一用 JS 的 isMobile 控制，不依赖 md:flex 媒体查询——
            后者在部分路由的样式包里未生效，会让 hidden 一直压着、把手 display:none。 */}
        {!isMobile && (
          <button
            type="button"
            className="flex absolute top-1/2 -translate-y-1/2 z-[200] items-center justify-center h-12 w-5 rounded-r-lg bg-gray-50 text-gray-500 hover:bg-gray-100 hover:text-gray-700 transition-all duration-200"
            style={{ left: effectiveWidth }}
            onClick={toggleCollapsed}
            aria-label={isCollapsed ? "展开侧边栏" : "收起侧边栏"}
            title={isCollapsed ? "展开侧边栏" : "收起侧边栏"}
          >
            {/* 描边图标用 currentColor，颜色随按钮 text-* 变化 */}
            <SvgIcon
              name={isCollapsed ? "arrow-right" : "arrow-left"}
              size={16}
            />
          </button>
        )}
      </div>

      {/* 移动端遮罩 */}
      {isMobile && open && (
        <div
          className="md:hidden fixed inset-0 z-[90] bg-black/40 animate-overlay-in"
          onClick={close}
        />
      )}

      {/* 移动端左侧中间切换按钮 */}
      <button
        type="button"
        className="md:hidden fixed top-1/2 -translate-y-1/2 z-[110] flex items-center justify-center h-12 w-6 rounded-r-lg bg-white border border-l-0 border-[#E5E7EB] shadow-md transition-all duration-300"
        style={{ left: open ? mobileWidth : 0 }}
        onClick={toggle}
        aria-label={open ? "关闭侧边栏" : "打开侧边栏"}
      >
        <SvgIcon name={open ? "arrow-left" : "arrow-right"} size={14} color="#6B7280" />
      </button>
    </>
  );
}

export default ResponsiveSidebar;
