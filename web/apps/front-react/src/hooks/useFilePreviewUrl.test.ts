import { describe, expect, it, vi, beforeEach } from 'vitest'

const { getPreviewToken } = vi.hoisted(() => ({ getPreviewToken: vi.fn() }))

vi.mock('@/api/modules/files', () => ({
  default: { getPreviewToken },
}))

import { resolveFilePreviewUrl } from './useFilePreviewUrl'

describe('resolveFilePreviewUrl', () => {
  beforeEach(() => {
    getPreviewToken.mockReset()
    getPreviewToken.mockResolvedValue({ token: 'file-token', expires_at: Date.now() + 30 * 60_000 })
  })

  it('leaves anonymous public preview URLs untouched', async () => {
    const url = 'http://api.local/api/preview/abc123.pdf'
    await expect(resolveFilePreviewUrl('F1', url)).resolves.toBe(url)
    expect(getPreviewToken).not.toHaveBeenCalled()
  })

  it('appends a file-scoped token to authenticated preview URLs', async () => {
    const url = 'http://api.local/api/files/F1/preview/knowledge_file_F1_a.docx'
    await expect(resolveFilePreviewUrl('F1', url)).resolves.toBe(
      'http://api.local/api/files/F1/preview/knowledge_file_F1_a.docx?token=file-token',
    )
    expect(getPreviewToken).toHaveBeenCalledWith('F1')
  })

  it('reuses the cached token for the same file', async () => {
    const url = 'http://api.local/api/files/F2/preview/doc.pdf'
    await resolveFilePreviewUrl('F2', url)
    await resolveFilePreviewUrl('F2', url)
    expect(getPreviewToken).toHaveBeenCalledTimes(1)
  })

  it('does not touch URLs that already carry a token or are blobs', async () => {
    const withToken = 'http://api.local/api/files/F3/preview/a.md?token=existing'
    await expect(resolveFilePreviewUrl('F3', withToken)).resolves.toBe(withToken)
    await expect(resolveFilePreviewUrl('F4', 'blob:http://local/123')).resolves.toBe(
      'blob:http://local/123',
    )
    expect(getPreviewToken).not.toHaveBeenCalled()
  })

  it('returns undefined for empty urls', async () => {
    await expect(resolveFilePreviewUrl('F5', '')).resolves.toBeUndefined()
  })
})
