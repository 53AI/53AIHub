import { describe, it, expect } from 'vitest'
import { formatFileInfo } from '../transform'

describe('formatFileInfo 扩展名识别', () => {
  const cases = [
    ['报告.PDF.md', 'pdf', '报告.PDF'],
    ['报告.Pdf.md', 'pdf', '报告.Pdf'],
    ['报告.pdf.md', 'pdf', '报告.pdf'],
    ['说明.DOCX.md', 'docx', '说明.DOCX'],
    ['表格.XLSX.md', 'xlsx', '表格.XLSX'],
    ['演示.PPTX.md', 'pptx', '演示.PPTX'],
    ['图片.PNG.md', 'png', '图片.PNG'],
    ['附件.XML.md', 'xml', '附件.XML'],
    ['笔记.md', 'md', '笔记.md'],
    ['v0.3.1.md', 'md', 'v0.3.1'],
  ] as const

  it.each(cases)('%s -> ext=%s', (name, ext, fname) => {
    expect(formatFileInfo(name)).toMatchObject({ ext, fname })
  })
})
