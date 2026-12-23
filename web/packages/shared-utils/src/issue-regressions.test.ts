import { describe, it, expect, vi, afterEach } from 'vitest'
import { formatFileInfo, isOfficeFile, getOfficeFileType } from './file'
import { isInternalNetwork } from './url'
import { appendJsonTokenToUrl, decodeJsonToken } from './json-token'
import { getCurrentQuarter, getCurrentYear, getLastTimeAsMonth } from './moment'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('file extensions', () => {
  it('normalizes uppercase and handles names without extensions', () => {
    expect(formatFileInfo('Report.PDF').ext).toBe('pdf')
    expect(formatFileInfo('Report.PDF.MD').ext).toBe('pdf')
    expect(formatFileInfo('README').icon).toBe('/images/file/unknown.png')
    expect(isOfficeFile('DOCX')).toBe(true)
    expect(getOfficeFileType('DOCX')).toBe('doc')
  })
})

describe('internal network', () => {
  it('recognizes IPv6 local ranges', () => {
    for (const hostname of ['[fd00::1]', '[fc12:3456::1]', '[fe80::1]', '[::1]']) {
      vi.stubGlobal('window', { location: { hostname } })
      expect(isInternalNetwork()).toBe(true)
    }
    vi.stubGlobal('window', { location: { hostname: '[2001:db8::1]' } })
    expect(isInternalNetwork()).toBe(false)
  })
})

describe('relative token URLs', () => {
  it('replaces existing tokens before fragments', () => {
    const result = appendJsonTokenToUrl('/share?t=old#section', { id: 1 })
    const url = new URL(result, 'https://example.com')
    expect(url.hash).toBe('#section')
    expect(url.searchParams.getAll('t')).toHaveLength(1)
    expect(decodeJsonToken(url.searchParams.get('t'))).toEqual({ id: 1 })
  })
})

describe('calendar boundaries', () => {
  it('handles month ends', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 4, 31, 12))
    expect(getCurrentQuarter('YYYY-MM-DD')).toBe('2026-04-01')
    expect(getCurrentYear('YYYY-MM-DD')).toBe('2026-01-01')
    vi.setSystemTime(new Date(2026, 2, 31, 12))
    expect(getLastTimeAsMonth(1, 'YYYY-MM-DD')).toBe('2026-02-28')
  })
})
