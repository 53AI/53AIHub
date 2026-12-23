import { beforeEach, describe, expect, it, vi } from 'vitest'

const childrenMock = vi.fn()

vi.mock('@/api/modules/files', () => ({
  default: { children: childrenMock },
}))

const { useLibraryStore } = await import('./library')

describe('library store loadDir 路径规范化', () => {
  beforeEach(() => {
    childrenMock.mockReset()
    childrenMock.mockResolvedValue({ entries: [] })
    useLibraryStore.setState({
      library_id: 'iAGDfa',
      files: [],
      dirLoaded: { '/': true },
    })
  })

  it('相对路径补前导斜杠后再请求并记录 dirLoaded', async () => {
    await useLibraryStore.getState().loadDir('A/B')

    expect(childrenMock).toHaveBeenCalledWith(
      expect.objectContaining({ library_id: 'iAGDfa', path: '/A/B' }),
    )
    expect(useLibraryStore.getState().dirLoaded['/A/B']).toBe(true)
  })

  it('绝对路径与相对路径命中同一份缓存', async () => {
    await useLibraryStore.getState().loadDir('A/B')
    await useLibraryStore.getState().loadDir('/A/B')

    expect(childrenMock).toHaveBeenCalledTimes(1)
  })
})
