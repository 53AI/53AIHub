/**
 * 去掉文件名末尾的扩展名后缀（大小写不敏感）。
 * fileExt 为 md 时去掉 .md；否则去掉 .<fileExt>（如 .pdf）。
 */
export function stripFileExt(name: string, fileExt?: string): string {
  if (!name) return name
  const suffix = fileExt && fileExt.toLowerCase() !== 'md' ? `.${fileExt}` : '.md'
  if (!name.toLowerCase().endsWith(suffix.toLowerCase())) return name
  return name.slice(0, name.length - suffix.length)
}

/**
 * 按 files.path 约定拼出「真实扩展名 + .md」的文件名。
 * 例：('报告', 'pdf') -> '报告.pdf.md'；('笔记', 'md') -> '笔记.md'
 */
export function withMarkdownSuffix(baseName: string, fileExt?: string): string {
  const ext = (fileExt || '').replace(/^\./, '').toLowerCase()
  return ext && ext !== 'md' ? `${baseName}.${ext}.md` : `${baseName}.md`
}
