import { describe, expect, it } from 'vitest'
import { buildPresetIconUrl } from '@km/shared-utils'

describe('buildPresetIconUrl', () => {
  it('preserves the API host and generates a stable composed image URL', () => {
    const url = new URL(
      buildPresetIconUrl(
        'https://km.example.com/api/images/icon/icon34.png',
        '#2563EB1A',
        '#2563EB',
        { radius: 10 }
      )
    )

    expect(url.origin).toBe('https://km.example.com')
    expect(url.pathname).toBe('/api/preset-icon')
    expect(url.searchParams.get('icon')).toBe('34')
    expect(url.searchParams.get('bg')).toBe('#2563EB1A')
    expect(url.searchParams.get('fg')).toBe('#2563EB')
    expect(url.searchParams.get('radius')).toBe('10')
  })

  it('retains reverse-proxy prefixes and defaults to the server-side circle', () => {
    const url = new URL(
      buildPresetIconUrl(
        'https://km.example.com/hub/api/images/icon/icon1.png',
        '#38C19E1A',
        '#38C19E'
      )
    )

    expect(url.pathname).toBe('/hub/api/preset-icon')
    expect(url.searchParams.has('radius')).toBe(false)
  })

  it('rejects non-preset icons', () => {
    expect(() =>
      buildPresetIconUrl(
        'https://km.example.com/api/images/custom/avatar.png',
        '#2563EB1A',
        '#2563EB'
      )
    ).toThrow('Unsupported preset icon path')
  })
})
