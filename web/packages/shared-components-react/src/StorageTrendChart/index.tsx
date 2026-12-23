import { useId } from 'react'
import { Empty } from 'antd'

export interface StorageTrendPoint {
  stat_date: string
  used_bytes: number
}

export interface StorageTrendChartProps {
  points: StorageTrendPoint[]
  height?: number
  emptyText?: string
}

const WIDTH = 760
const PADDING_LEFT = 64
const PADDING_RIGHT = 16
const PADDING_TOP = 16
const PADDING_BOTTOM = 30

function niceMax(value: number) {
  if (value <= 0) return 1
  const exponent = Math.pow(10, Math.floor(Math.log10(value)))
  const fraction = value / exponent
  const nice = fraction <= 1 ? 1 : fraction <= 2 ? 2 : fraction <= 5 ? 5 : 10
  return nice * exponent
}

// 同一张图的刻度必须共用单位，否则会出现「768.00MB / 1.50GB」这种一行两种单位。
const UNIT_STEPS = [
  { limit: 1024, divisor: 1, suffix: 'B' },
  { limit: 1024 ** 3, divisor: 1024, suffix: 'KB' },
  { limit: 1024 ** 4, divisor: 1024 ** 2, suffix: 'MB' },
  { limit: Infinity, divisor: 1024 ** 3, suffix: 'GB' },
]

function pickUnit(maxValue: number) {
  return UNIT_STEPS.find(step => maxValue < step.limit) || UNIT_STEPS[UNIT_STEPS.length - 1]
}

function shortDate(value: string) {
  const match = value.match(/(\d{4})-(\d{2})-(\d{2})/)
  return match ? `${match[2]}-${match[3]}` : value
}

export function StorageTrendChart({ points, height = 220, emptyText = '暂无趋势数据' }: StorageTrendChartProps) {
  const gradientId = useId().replace(/:/g, '')
  if (!points.length) {
    return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={emptyText} />
  }

  const chartWidth = WIDTH - PADDING_LEFT - PADDING_RIGHT
  const chartHeight = height - PADDING_TOP - PADDING_BOTTOM
  const maxValue = niceMax(Math.max(...points.map(point => point.used_bytes || 0)))
  const unit = pickUnit(maxValue)
  const formatInUnit = (bytes: number) => `${Number((bytes / unit.divisor).toFixed(2))}${unit.suffix}`
  const x = (index: number) =>
    PADDING_LEFT + (points.length === 1 ? chartWidth / 2 : (index / (points.length - 1)) * chartWidth)
  const y = (value: number) => PADDING_TOP + chartHeight - (Math.max(0, value) / maxValue) * chartHeight
  const linePath = points.map((point, index) => `${index === 0 ? 'M' : 'L'}${x(index)},${y(point.used_bytes || 0)}`).join(' ')
  const areaPath = `${linePath} L${x(points.length - 1)},${PADDING_TOP + chartHeight} L${x(0)},${PADDING_TOP + chartHeight} Z`
  const labelIndexes = Array.from(
    new Set([0, Math.round((points.length - 1) / 5), Math.round(((points.length - 1) * 2) / 5), Math.round(((points.length - 1) * 3) / 5), Math.round(((points.length - 1) * 4) / 5), points.length - 1]),
  )
  const ticks = [0, 0.25, 0.5, 0.75, 1]

  return (
    <div className="w-full overflow-hidden" style={{ height }}>
      <svg
        viewBox={`0 0 ${WIDTH} ${height}`}
        width="100%"
        height="100%"
        role="img"
        aria-label="存储用量趋势"
        preserveAspectRatio="xMidYMid meet"
      >
        <defs>
          <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#1677ff" stopOpacity="0.28" />
            <stop offset="100%" stopColor="#1677ff" stopOpacity="0.02" />
          </linearGradient>
        </defs>
        {ticks.map(tick => {
          const tickY = PADDING_TOP + chartHeight - tick * chartHeight
          return (
            <g key={tick}>
              <line
                x1={PADDING_LEFT}
                x2={WIDTH - PADDING_RIGHT}
                y1={tickY}
                y2={tickY}
                stroke="#E5E7EB"
                strokeDasharray={tick === 0 ? undefined : '4 4'}
              />
              <text x={PADDING_LEFT - 10} y={tickY + 4} textAnchor="end" fill="#8c8c8c" fontSize="11">
                {formatInUnit(maxValue * tick)}
              </text>
            </g>
          )
        })}
        <path d={areaPath} fill={`url(#${gradientId})`} />
        <path d={linePath} fill="none" stroke="#1677ff" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />
        {points.map((point, index) => (
          <g key={`${point.stat_date}-${index}`}>
            <circle cx={x(index)} cy={y(point.used_bytes || 0)} r="3" fill="#fff" stroke="#1677ff" strokeWidth="2">
              <title>{`${point.stat_date} ${formatInUnit(point.used_bytes || 0)}`}</title>
            </circle>
            {labelIndexes.includes(index) && (
              <text x={x(index)} y={height - 10} textAnchor="middle" fill="#8c8c8c" fontSize="11">
                {shortDate(point.stat_date)}
              </text>
            )}
          </g>
        ))}
      </svg>
    </div>
  )
}

export default StorageTrendChart
