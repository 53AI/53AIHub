import type { ReactElement } from 'react'
import { SvgIcon } from '@km/shared-components-react'
import type { TranscriptSpeakerStats } from '@/api/modules/recording/types'

/**
 * 转写 Tab 顶部「发言人统计」横幅 —— 关联发言人的**唯一入口**。
 *
 * 与 KM-Record `widgets/detail/transcript_panel.dart` 的统计卡片同构：
 * 浅灰底、people 图标、统计文案 + 右侧箭头，整条可点。行内不再放「关联」
 * 按钮（一个说话人往往散落在几十行里，逐行点既不必要也容易点错人）。
 */
interface TranscriptSpeakerBannerProps {
  /** 后端统计（剥注释前算好）；null = 旧后端未下发，降级成只显示总数 */
  speakerStats: TranscriptSpeakerStats | null
  /** 统计缺失时用来兜底的总发言人数（前端按列表去重数出来） */
  fallbackTotal: number
  /** 点击横幅：打开关联发言人抽屉（不指定说话人，由抽屉自己选默认位） */
  onOpen?: () => void
}

/**
 * 统计文案。后端 summary 形如「识别到4位发言人 2人已确认·2人待关联」，
 * 两段之间是空格，直接展示会黏在一起 —— 与 KM-Record
 * `SpeakerStats.summaryText` 一样把「发言人」后的空白换成全角逗号，
 * 措辞本身仍由后端决定（不在前端拼业务文案）。
 */
function bannerText(speakerStats: TranscriptSpeakerStats | null, fallbackTotal: number): string {
  const summary = speakerStats?.summary?.trim()
  if (summary) return summary.replace(/(发言人)\s+/, '$1，')
  return `识别到 ${fallbackTotal} 位发言人`
}

export function TranscriptSpeakerBanner({
  speakerStats,
  fallbackTotal,
  onOpen,
}: TranscriptSpeakerBannerProps): ReactElement {
  const clickable = Boolean(onOpen)
  return (
    <div
      className={`flex w-full items-center gap-2 rounded-lg bg-[#F8F9FA] px-3.5 py-2.5 transition-colors ${
        clickable ? 'cursor-pointer hover:bg-[#F0F3FA]' : ''
      }`}
      onClick={onOpen}
      // 只读场景（分享页等不传 onOpen）保留统计展示，但不暗示可点
      role={clickable ? 'button' : undefined}
    >
      <SvgIcon name="people" size={18} className="shrink-0 text-[#F97316]" />
      <span className="flex-1 text-[13.5px] font-medium text-[#333332]">
        {bannerText(speakerStats, fallbackTotal)}
      </span>
      {clickable && <SvgIcon name="arrow-right" size={16} className="shrink-0 text-[#9CA3AF]" />}
    </div>
  )
}

export default TranscriptSpeakerBanner
