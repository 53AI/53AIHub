import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { buildPresetIconUrl } from '@km/shared-utils'
import {
  buildPresetIconList,
  PresetIconPicker,
  type PresetIconPickerProps,
} from '../../../../packages/shared-components-react/src/PresetIconPicker'

type MockSafeImageProps = {
  src?: string
  alt?: string
  className?: string
  fallback?: string
  style?: React.CSSProperties
}

type MockCropperDialogProps = {
  onConfirm: (data: { url: string; preview_key?: string }) => void
}

type MockCropperDialogRef = {
  uploadFile: () => void
  open: (url: string) => void
}

vi.mock('../../../../packages/shared-components-react/src/SafeImage', async () => {
  const React = await import('react')
  return {
    default: ({ src, alt, className, fallback, style }: MockSafeImageProps) =>
      React.createElement('img', {
        src,
        alt,
        className,
        style,
        'data-fallback': fallback,
      }),
  }
})

vi.mock('../../../../packages/shared-components-react/src/CropperDialog', async () => {
  const React = await import('react')
  return {
    CropperDialog: React.forwardRef<MockCropperDialogRef, MockCropperDialogProps>(
      ({ onConfirm }, ref) => {
        React.useImperativeHandle(ref, () => ({
          uploadFile: vi.fn(),
          open: vi.fn(),
        }))
        return React.createElement(
          'button',
          {
            type: 'button',
            'data-testid': 'confirm-upload',
            onClick: () => onConfirm({ url: 'https://km.example.com/uploaded.png' }),
          },
          'confirm upload',
        )
      },
    ),
  }
})

const ICON_BASE_URL = 'https://km.example.com/api/images'
const DEFAULT_LOGO = 'https://km.example.com/api/images/agent/workbench.png'

const baseProps: Omit<PresetIconPickerProps, 'value'> = {
  iconBaseUrl: ICON_BASE_URL,
  onUpload: async () => ({ url: 'https://km.example.com/uploaded.png' }),
  locale: {
    imageValidator: '',
    sizeLimit: '',
    uploadFailed: '',
    cancel: '',
    reset: '',
    confirm: '',
    reupload: '',
    preview: '',
  },
}

describe('PresetIconPicker', () => {
  it('builds all 34 preset icon URLs using the knowledge icon path convention', () => {
    const icons = buildPresetIconList(`${ICON_BASE_URL}/`)

    expect(icons).toHaveLength(34)
    expect(icons[0]).toBe(`${ICON_BASE_URL}/icon/icon1.png`)
    expect(icons[33]).toBe(`${ICON_BASE_URL}/icon/icon34.png`)

    for (const icon of icons) {
      expect(() => buildPresetIconUrl(icon, '#2563EB1A', '#2563EB')).not.toThrow()
    }
  })

  it('shows the calling module default without changing the controlled value', () => {
    const onChange = vi.fn()
    render(
      <PresetIconPicker
        {...baseProps}
        value=""
        defaultIconUrl={DEFAULT_LOGO}
        onChange={onChange}
      />,
    )

    expect(screen.getByAltText('logo')).toHaveAttribute('src', DEFAULT_LOGO)
    expect(screen.getByAltText('logo')).toHaveAttribute('data-fallback', '/images/default_placeholder.png')
    expect(onChange).not.toHaveBeenCalled()

    fireEvent.click(screen.getByAltText('logo'))
    const backgroundOptions = screen.getByText('背景').nextElementSibling
    fireEvent.click(backgroundOptions?.children[1] as HTMLElement)
    expect(onChange).not.toHaveBeenCalled()
    expect(screen.getByAltText('logo')).toHaveAttribute('src', DEFAULT_LOGO)

    const firstPresetButton = screen.getAllByAltText('icon')[0].closest('button')
    expect(firstPresetButton).toHaveClass('!border-none')
    fireEvent.click(screen.getAllByAltText('icon')[33])
    expect(onChange).toHaveBeenCalledWith(
      buildPresetIconUrl(`${ICON_BASE_URL}/icon/icon34.png`, '#38C19E1A', '#38C19E'),
    )
  })
  it('does not apply a previously selected preset after the controlled value changes', () => {
    const onChange = vi.fn()
    const { rerender } = render(
      <PresetIconPicker {...baseProps} value="" defaultIconUrl={DEFAULT_LOGO} onChange={onChange} />,
    )

    fireEvent.click(screen.getByAltText('logo'))
    fireEvent.click(screen.getAllByAltText('icon')[33])
    expect(onChange).toHaveBeenCalledOnce()

    onChange.mockClear()
    const externalLogo = 'https://km.example.com/api/images/agent/another-agent.png'
    rerender(
      <PresetIconPicker {...baseProps} value={externalLogo} defaultIconUrl={DEFAULT_LOGO} onChange={onChange} />,
    )

    const backgroundOptions = screen.getByText('背景').nextElementSibling
    fireEvent.click(backgroundOptions?.children[1] as HTMLElement)

    expect(onChange).not.toHaveBeenCalled()
    expect(screen.getByAltText('logo')).toHaveAttribute('src', externalLogo)
  })

  it('uses the valid preset URL when a user selects an icon', () => {
    const onChange = vi.fn()
    render(<PresetIconPicker {...baseProps} value="" defaultIconUrl={DEFAULT_LOGO} onChange={onChange} />)

    fireEvent.click(screen.getByAltText('logo'))
    const icons = screen.getAllByAltText('icon')
    fireEvent.click(icons[33])

    expect(onChange).toHaveBeenCalledWith(
      buildPresetIconUrl(`${ICON_BASE_URL}/icon/icon34.png`, '#2563EB1A', '#2563EB'),
    )
  })

  it('keeps the knowledge library initial onIconParams and onChange callbacks in sync', () => {
    const onChange = vi.fn()
    const onIconParams = vi.fn()
    render(<PresetIconPicker {...baseProps} value="" onChange={onChange} onIconParams={onIconParams} />)

    expect(onIconParams).toHaveBeenCalledWith({
      icon: `${ICON_BASE_URL}/icon/icon1.png`,
      bgLight: '#2563EB1A',
      bgDark: '#2563EB',
    })
    expect(onChange).toHaveBeenCalledWith(
      buildPresetIconUrl(`${ICON_BASE_URL}/icon/icon1.png`, '#2563EB1A', '#2563EB'),
    )
    expect(screen.getByAltText('logo')).toHaveAttribute('src', `${ICON_BASE_URL}/icon/icon1.png`)
  })
  it('clears preset metadata and returns the uploaded image URL on upload confirmation', () => {
    const onChange = vi.fn()
    const onConfirm = vi.fn()
    const onIconParams = vi.fn()
    render(
      <PresetIconPicker
        {...baseProps}
        value=""
        defaultIconUrl={DEFAULT_LOGO}
        onChange={onChange}
        onConfirm={onConfirm}
        onIconParams={onIconParams}
      />,
    )

    fireEvent.click(screen.getByTestId('confirm-upload'))

    expect(onIconParams).toHaveBeenLastCalledWith({ icon: '', bgLight: '', bgDark: '' })
    expect(onChange).toHaveBeenCalledWith('https://km.example.com/uploaded.png')
    expect(onConfirm).toHaveBeenCalledWith({ url: 'https://km.example.com/uploaded.png' })
  })
})
