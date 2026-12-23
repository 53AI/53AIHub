import { Tooltip } from "antd";
import { SvgIcon } from "@km/shared-components-react";
import { useSidebar } from "@/contexts/SidebarContext";
import { t } from "@/locales";

type ExpandSidebarButtonProps = {
  /** 追加到按钮上的间距类名；页面标题行里需要和文字拉开距离时传 */
  className?: string;
};

/**
 * 主菜单（应用侧栏）展开入口。显隐与交互都按端分流。
 *
 * - 桌面端：折叠状态由 showSider 表示，收起时渲染，点击钉回来。
 * - 移动端：侧栏是覆盖式抽屉，开合由 siderVisible 表示。Layout 里按屏幕尺寸
 *   归位的那个 effect 会在移动端把 showSider 压成 false（它不是移动端的状态源），
 *   所以这里只认 siderVisible；点击也只调 openMobileSider，不去碰 showSider。
 */
export function ExpandSidebarButton({ className = "" }: ExpandSidebarButtonProps) {
  const { showSider, siderVisible, isMobile, handleToggle, openMobileSider } = useSidebar();

  const isSidebarOpen = isMobile ? siderVisible : showSider;
  if (isSidebarOpen) {
    return null;
  }

  return (
    <Tooltip title={t("chat.expand_side_bar")}>
      <div
        className={`flex-none size-7 rounded-md flex-center cursor-pointer hover:bg-[#ECEDEE] ${className}`}
        onClick={(e) => {
          // 按钮可能嵌在可点击的标题 / 卡片里（如录音预览标题栏），
          // 不吞掉冒泡会顺带触发外层跳转。
          e.stopPropagation();
          if (isMobile) {
            openMobileSider();
            return;
          }
          handleToggle();
        }}
      >
        <SvgIcon name="left-bar" />
      </div>
    </Tooltip>
  );
}

export default ExpandSidebarButton;
