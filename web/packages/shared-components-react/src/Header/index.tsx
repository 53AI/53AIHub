import type { ReactNode } from 'react'
import { LeftOutlined } from '@ant-design/icons'

export type HeaderProps = {
  /** 标题左侧附加内容 */
  titlePrefix?: ReactNode
  /** 标题右侧附加内容 */
  titleSuffix?: ReactNode
  /** 标题文案 */
  title?: string
  /** 右侧操作区 */
  right?: ReactNode
  /** 传入时显示返回按钮，点击即调用（路由跳转由调用方决定） */
  onBack?: () => void
  /** 外层附加 class，用于控制页面级间距 */
  className?: string
}

export function Header({
  className = '',
  title = '',
  titlePrefix,
  titleSuffix,
  right,
  onBack,
}: HeaderProps) {
  return (
    <div className={`flex-none flex items-center justify-between gap-3 ${className}`}>
      <div className="flex-1 flex items-center gap-3">
        {onBack && (
          <div
            className="w-7 h-7 flex items-center justify-center cursor-pointer hover:bg-gray-100 rounded"
            onClick={onBack}
          >
            <LeftOutlined style={{ fontSize: 18 }} />
          </div>
        )}
        {titlePrefix}
        <h2 className="text-[26px] text-primary font-semibold">{title}</h2>
        {titleSuffix}
      </div>
      {right}
    </div>
  )
}

export default Header
