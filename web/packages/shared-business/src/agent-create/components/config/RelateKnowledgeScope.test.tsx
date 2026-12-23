import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AdapterProvider } from '../../adapters'
import type { IAgentCreateAdapter, KnowledgeScopeTreeNode } from '../../adapters/types'
import { useAgentFormStore } from '../../store'
import { RelateKnowledgeScope } from './RelateKnowledgeScope'

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: ({ name }: { name: string }) => <span data-testid={`icon-${name}`} />,
  SafeImage: () => <span data-testid="safe-image" />,
  Search: ({
    value,
    onChange,
    placeholder
  }: {
    value?: string
    onChange?: (v: string) => void
    placeholder?: string
  }) => (
    <input
      data-testid="scope-search"
      value={value || ''}
      placeholder={placeholder}
      onChange={(e) => onChange?.(e.target.value)}
    />
  )
}))

const mockTree: KnowledgeScopeTreeNode[] = [
  {
    id: 'sp1',
    name: '产品中心空间',
    type: 'space',
    children: [
      { id: 'lib1', name: '产品规格库', type: 'library', space_id: 'sp1' },
      { id: 'lib2', name: '售后 FAQ 库', type: 'library', space_id: 'sp1' }
    ]
  },
  {
    id: 'sp2',
    name: '研发文档空间',
    type: 'space',
    children: [{ id: 'lib3', name: '架构设计库', type: 'library', space_id: 'sp2' }]
  }
]

function createAdapter(
  loadKnowledgeScopeTree?: () => Promise<KnowledgeScopeTreeNode[]>
): IAgentCreateAdapter {
  return {
    t: (key: string) => key,
    loadKnowledgeScopeTree
  }
}

/** 找到名称所在行内的 checkbox（行 = Typography.Text 的父元素） */
function checkboxFor(labelText: string): HTMLInputElement {
  const matches = screen.getAllByText(labelText)
  const row = matches
    .map((el) => el.parentElement)
    .find((el) => el?.querySelector('input[type="checkbox"]'))
  const cb = row?.querySelector('input[type="checkbox"]')
  if (!cb) throw new Error(`checkbox not found for ${labelText}`)
  return cb as HTMLInputElement
}

describe('RelateKnowledgeScope', () => {
  beforeEach(() => {
    useAgentFormStore.getState().reset()
  })

  it('returns null when adapter does not provide loadKnowledgeScopeTree', () => {
    const { container } = render(
      <AdapterProvider adapter={createAdapter(undefined)}>
        <RelateKnowledgeScope />
      </AdapterProvider>
    )
    expect(container.firstChild).toBeNull()
  })

  it('loads tree, selects space and library, deduplicates child library under selected space', async () => {
    const loadTree = vi.fn().mockResolvedValue(mockTree)
    render(
      <AdapterProvider adapter={createAdapter(loadTree)}>
        <RelateKnowledgeScope />
      </AdapterProvider>
    )

    fireEvent.click(screen.getByLabelText('action.add'))

    await waitFor(() => {
      expect(loadTree).toHaveBeenCalledTimes(1)
      expect(screen.getAllByText('产品中心空间').length).toBeGreaterThan(0)
      expect(screen.getByText('架构设计库')).toBeTruthy()
    })

    // 先选 sp1 下的 lib1，再选整个 sp1（应自动去重移除 lib1）
    fireEvent.click(checkboxFor('产品规格库'))
    fireEvent.click(checkboxFor('产品中心空间'))

    // 切到 sp2，选 lib3
    fireEvent.click(screen.getByText('研发文档空间'))
    fireEvent.click(checkboxFor('架构设计库'))

    fireEvent.click(screen.getByText('action.confirm'))

    await waitFor(() => {
      const setting = useAgentFormStore.getState().form_data.settings.knowledge_scope_setting
      expect(setting).toEqual({
        enable: true,
        space_ids: ['sp1'],
        library_ids: ['lib3'],
        public_access: true
      })
    })
  })
})
