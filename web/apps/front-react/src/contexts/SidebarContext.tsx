import { createContext, useContext } from "react";

type SidebarContextType = {
  /** 桌面端侧栏是否常显（false = 折叠状态） */
  showSider: boolean;
  /** 侧栏内容是否可见：移动端是覆盖式抽屉的开合，桌面端是折叠态的悬停/临时展开 */
  siderVisible: boolean;
  isMobile: boolean;
  /** 通用开合：移动端切 siderVisible，桌面端切 showSider */
  handleToggle: () => void;
  /** 只打开移动端抽屉，不动 showSider。页面里的展开入口走这条 */
  openMobileSider: () => void;
};

const noop = () => {};

export const SidebarContext = createContext<SidebarContextType>({
  showSider: true,
  siderVisible: false,
  isMobile: false,
  handleToggle: noop,
  openMobileSider: noop,
});

export function useSidebar() {
  return useContext(SidebarContext);
}
