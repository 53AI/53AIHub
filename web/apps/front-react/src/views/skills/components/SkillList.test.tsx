/**
 * SkillList 组件单元测试
 *
 * 覆盖范围：排序、按分组过滤、关键词过滤、分页切片、加载骨架屏、空状态、
 * 以及抽屉开关（由卡片回调触发）。
 */

import { render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import SkillList from './SkillList'

vi.mock('./Card', () => ({
  default: ({
    skill,
    onOpenEnvSettings
  }: {
    skill: { id: string; display_name: string }
    onOpenEnvSettings?: () => void
  }) => (
    <div data-testid={`card-${skill.id}`}>
      <span>{skill.display_name}</span>
      <button type="button" onClick={() => onOpenEnvSettings?.()}>
        env-{skill.id}
      </button>
    </div>
  )
}))

vi.mock('./SkillEnvVarsDrawer', () => ({
  default: ({ open, skillId }: { open: boolean; skillId: string }) =>
    open ? <div data-testid="env-drawer">{skillId}</div> : null
}))

const makeSkill = (id: string, overrides: Record<string, unknown> = {}) => ({
  id,
  eid: 1,
  logo: '',
  group_ids: [] as number[],
  source_type: 'zip' as const,
  skill_name: `skill-${id}`,
  sort: 0,
  display_name: `技能 ${id}`,
  description: '描述',
  version: 'v1.0.0',
  usage_guide: '',
  origin_zip_name: '',
  origin_zip_size: 0,
  origin_zip_sha256: '',
  publish_status: 'published' as const,
  admin_status: 'enabled' as const,
  risk_level: 'low' as const,
  score_integrity: 0,
  score_practicality: 0,
  score_safety: 0,
  score_code_quality: 0,
  score_doc_quality: 0,
  scan_message: '',
  created_time: 0,
  updated_time: 0,
  binding_id: `binding-${id}`,
  added: false,
  binding_status: 'enabled' as const,
  ...overrides
})

const renderList = (props: Partial<React.ComponentProps<typeof SkillList>> = {}) =>
  render(<SkillList list={[]} type="explore" {...props} />)

describe('SkillList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  describe('列表渲染与过滤', () => {
    it('无数据时显示空状态', () => {
      renderList({ list: [] })

      expect(screen.getByText(t('common.no_data'))).toBeInTheDocument()
    })

    it('按 list 顺序渲染全部卡片', () => {
      renderList({
        list: [makeSkill('a') as never, makeSkill('b') as never]
      })

      expect(screen.getByTestId('card-a')).toBeInTheDocument()
      expect(screen.getByTestId('card-b')).toBeInTheDocument()
    })

    it('按 created_time 降序排序', () => {
      renderList({
        list: [
          makeSkill('old', { created_time: 1 }) as never,
          makeSkill('new', { created_time: 9 }) as never
        ]
      })

      const cards = screen.getAllByTestId(/^card-/)
      expect(cards[0]).toHaveAttribute('data-testid', 'card-new')
    })

    it('groupId 存在时只保留包含该分组的技能', () => {
      renderList({
        list: [
          makeSkill('in', { group_ids: [7] }) as never,
          makeSkill('out', { group_ids: [8] }) as never
        ],
        groupId: 7
      })

      expect(screen.getByTestId('card-in')).toBeInTheDocument()
      expect(screen.queryByTestId('card-out')).not.toBeInTheDocument()
    })

    it('关键词匹配 display_name / skill_name / description', () => {
      renderList({
        list: [
          makeSkill('name', { display_name: '腾讯会议' }) as never,
          makeSkill('skillname', { skill_name: 'meeting-tool' }) as never,
          makeSkill('desc', { description: '支持会议纪要' }) as never,
          makeSkill('none', {
            display_name: '别的',
            skill_name: 'other',
            description: '无关'
          }) as never
        ],
        keyword: '会议'
      })

      expect(screen.getByTestId('card-name')).toBeInTheDocument()
      expect(screen.getByTestId('card-desc')).toBeInTheDocument()
      expect(screen.queryByTestId('card-none')).not.toBeInTheDocument()
    })

    it('关键词匹配大小写不敏感', () => {
      renderList({
        list: [makeSkill('a', { skill_name: 'Meeting-Tool' }) as never],
        keyword: 'meeting'
      })

      expect(screen.getByTestId('card-a')).toBeInTheDocument()
    })

    it('关键词过滤后无命中时显示空状态', () => {
      renderList({
        list: [makeSkill('a') as never],
        keyword: '不存在的词'
      })

      expect(screen.getByText(t('common.no_data'))).toBeInTheDocument()
    })
  })

  describe('分页切片', () => {
    it('pageSize 设置后只渲染当前页数据', () => {
      const list = Array.from(
        { length: 5 },
        (_, i) => makeSkill(`s${i}`, { created_time: 100 - i }) as never
      )
      renderList({ list, page: 2, pageSize: 2 })

      const cards = screen.getAllByTestId(/^card-/)
      expect(cards).toHaveLength(2)
      expect(cards[0]).toHaveAttribute('data-testid', 'card-s2')
      expect(cards[1]).toHaveAttribute('data-testid', 'card-s3')
    })

    it('未设置 pageSize 时不做切片', () => {
      const list = Array.from({ length: 5 }, (_, i) => makeSkill(`s${i}`) as never)
      renderList({ list })

      expect(screen.getAllByTestId(/^card-/)).toHaveLength(5)
    })

    it('页码越界时渲染空列表（切片结果为空）', () => {
      renderList({
        list: [makeSkill('a') as never],
        page: 3,
        pageSize: 2
      })

      expect(screen.queryByTestId('card-a')).not.toBeInTheDocument()
      expect(screen.getByText(t('common.no_data'))).toBeInTheDocument()
    })
  })

  describe('加载状态', () => {
    it('loading 时显示骨架屏且不渲染卡片', () => {
      const { container } = renderList({
        list: [makeSkill('a') as never],
        loading: true
      })

      expect(container.querySelectorAll('.animate-pulse')).toHaveLength(6)
      expect(screen.queryByTestId('card-a')).not.toBeInTheDocument()
    })
  })

  describe('环境变量抽屉', () => {
    it('点击卡片的环境变量按钮打开对应技能的抽屉', async () => {
      const { default: userEvent } = await import('@testing-library/user-event')
      const user = userEvent.setup()
      renderList({ list: [makeSkill('a') as never] })

      expect(screen.queryByTestId('env-drawer')).not.toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'env-a' }))

      expect(screen.getByTestId('env-drawer')).toHaveTextContent('a')
    })
  })
})
