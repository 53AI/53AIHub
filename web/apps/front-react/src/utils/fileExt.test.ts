import { describe, it, expect } from 'vitest'
import { stripFileExt, withMarkdownSuffix } from './fileExt'

describe('stripFileExt', () => {
  it('大小写不敏感地剥掉真实扩展名', () => {
    expect(stripFileExt('文档.PDF', 'pdf')).toBe('文档')
    expect(stripFileExt('文档.Pdf', 'pdf')).toBe('文档')
    expect(stripFileExt('文档.pdf', 'pdf')).toBe('文档')
  })

  it('md 文件剥掉 .md', () => {
    expect(stripFileExt('笔记.md', 'md')).toBe('笔记')
  })

  it('后缀不匹配时原样返回', () => {
    expect(stripFileExt('文档.PDF', 'docx')).toBe('文档.PDF')
  })
})

describe('withMarkdownSuffix', () => {
  it('非 md 扩展名拼出 .ext.md', () => {
    expect(withMarkdownSuffix('报告', 'PDF')).toBe('报告.pdf.md')
    expect(withMarkdownSuffix('报告', 'pdf')).toBe('报告.pdf.md')
  })

  it('md 或空扩展名只拼 .md', () => {
    expect(withMarkdownSuffix('笔记', 'md')).toBe('笔记.md')
    expect(withMarkdownSuffix('笔记')).toBe('笔记.md')
    expect(withMarkdownSuffix('笔记', '')).toBe('笔记.md')
  })
})
