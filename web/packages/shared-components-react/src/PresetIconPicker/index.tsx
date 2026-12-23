import { useEffect, useImperativeHandle, useRef, useState, forwardRef } from 'react'
import { Button, Popover } from 'antd'
import { CloseOutlined, PlusOutlined } from '@ant-design/icons'
import { buildPresetIconUrl } from '@km/shared-utils'
import { CropperDialog, type CropperDialogProps, type CropperDialogRef } from '../CropperDialog'
import SafeImage from '../SafeImage'

type BgColor = {
  dark: string
  light: string
}

export type PresetIconParams = {
  icon: string
  bgLight: string
  bgDark: string
}

export type PresetIconPickerProps = {
  value?: string
  disabled?: boolean
  showBg?: boolean
  showUpload?: boolean
  defaultColor?: string
  cropperDisabled?: boolean
  allowTypeList?: string[]
  className?: string
  iconBaseUrl: string
  /** 当前业务模块的默认图标；为空时继续使用预设图标。 */
  defaultIconUrl?: string
  replaceText?: string
  onChange?: (value: string) => void
  onConfirm?: (result: { url: string; preview_key?: string }) => void
  onIconParams?: (data: PresetIconParams) => void
  onUpload: CropperDialogProps['onUpload']
  locale: CropperDialogProps['locale']
}

export type PresetIconPickerRef = {
  open: () => void
  close: () => void
}

const BG_LIST: BgColor[] = [
  { dark: '#2563EB', light: '#2563EB1A' },
  { dark: '#38C19E', light: '#38C19E1A' },
  { dark: '#8063E3', light: '#8063E31A' },
  { dark: '#F0806E', light: '#F0806E1A' },
  { dark: '#DCA900', light: '#DCA9001A' },
  { dark: '#75819C', light: '#75819C1A' },
  { dark: '#999999', light: '#9999991A' },
]

const ICON_COUNT = 34

export const buildPresetIconList = (iconBaseUrl: string): string[] => {
  const base = iconBaseUrl.replace(/\/+$/, '')
  return Array.from({ length: ICON_COUNT }, (_, index) => `${base}/icon/icon${index + 1}.png`)
}

export const PresetIconPicker = forwardRef<PresetIconPickerRef, PresetIconPickerProps>(
  (
    {
      value = '',
      disabled = false,
      showBg = true,
      showUpload = true,
      defaultColor,
      cropperDisabled = false,
      allowTypeList = ['jpg', 'png', 'jpeg'],
      className = '',
      iconBaseUrl,
      defaultIconUrl,
      replaceText = '替换',
      onChange,
      onConfirm,
      onIconParams,
      onUpload,
      locale,
    },
    ref
  ) => {
    const iconList = buildPresetIconList(iconBaseUrl)
    const [popoverVisible, setPopoverVisible] = useState(false)
    const [showModelValue, setShowModelValue] = useState(!!value)
    const [defaultBg, setDefaultBg] = useState<BgColor | null>(
      BG_LIST.find((item) => item.dark === defaultColor) || BG_LIST[0]
    )
    const [defaultIcon, setDefaultIcon] = useState<string>(iconList[0])
    const [selectedPresetIcon, setSelectedPresetIcon] = useState<string | null>(null)
    const lastPresetValueRef = useRef<string | null>(null)
    const cropperRef = useRef<CropperDialogRef>(null)

    const getFallbackUrl = (src: string): string => {
      if (defaultIconUrl && src !== defaultIconUrl) return defaultIconUrl
      return onIconParams
        ? '/images/space/knowledge-icon.png'
        : '/images/default_placeholder.png'
    }

    useImperativeHandle(ref, () => ({
      open: () => setPopoverVisible(true),
      close: () => setPopoverVisible(false),
    }))

    const handleShowIcon = (icon = defaultIcon, bgValue = defaultBg) => {
      if (!(showBg ? bgValue : true) || !icon) return

      const params = {
        icon,
        bgLight: bgValue?.light || '',
        bgDark: bgValue?.dark || '',
      }

      try {
        // 先校验并生成 URL，再更新预览状态，避免错误地址把当前有效图标隐藏。
        const presetUrl = buildPresetIconUrl(icon, params.bgLight, params.bgDark)
        lastPresetValueRef.current = presetUrl
        onIconParams?.(params)
        onChange?.(presetUrl)
        setShowModelValue(false)
        setSelectedPresetIcon(icon)
      } catch (error) {
        console.error('Failed to build preset icon URL:', error)
      }
    }

    const handleChangeBg = (item: BgColor) => {
      setDefaultBg(item)
      const iconToUpdate = selectedPresetIcon || (!defaultIconUrl ? defaultIcon : null)
      if (iconToUpdate) handleShowIcon(iconToUpdate, item)
    }
    const handleSelectIcon = (item: string) => {
      setDefaultIcon(item)
      handleShowIcon(item, defaultBg)
    }

    const onSelectFile = () => {
      if (disabled) return
      cropperRef.current?.uploadFile()
    }

    const handleCropperConfirm = (data: { url: string; preview_key?: string }) => {
      lastPresetValueRef.current = null
      onIconParams?.({
        icon: '',
        bgLight: '',
        bgDark: '',
      })
      onChange?.(data.url)
      onConfirm?.(data)
      setShowModelValue(true)
      setSelectedPresetIcon(null)
      setPopoverVisible(false)
    }

    useEffect(() => {
      setShowModelValue(Boolean(value))
      if (!value || lastPresetValueRef.current !== value) {
        setSelectedPresetIcon(null)
      }
      lastPresetValueRef.current = null
    }, [value])
    // 知识库 SetIcon 的历史行为：首次无值时通过 onIconParams 生成第一枚预设图标。
    // 其它业务模块使用各自 defaultIconUrl，不在组件初始化时改写表单值。
    useEffect(() => {
      if (!value && onIconParams) {
        handleShowIcon()
      }
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [])

    const previewSrc = showModelValue && value ? value : selectedPresetIcon || defaultIconUrl || defaultIcon
    const isPresetPreview = !showModelValue && Boolean(selectedPresetIcon || !defaultIconUrl)
    const activePresetIcon = selectedPresetIcon || (!defaultIconUrl ? defaultIcon : null)
    const referenceContent = (
      <div
        className={'size-[50px] rounded-full overflow-hidden relative cursor-pointer flex justify-center items-center group ' + className}
        onClick={() => {
          if (!disabled) setPopoverVisible(true)
        }}
        style={{
          backgroundColor: showBg && isPresetPreview && defaultBg?.light ? defaultBg.light : 'transparent',
          pointerEvents: disabled ? 'none' : 'auto',
        }}
      >
        <SafeImage
          className={
            isPresetPreview ? 'size-7 object-cover -translate-y-[60px]' : 'w-full h-full object-cover'
          }
          style={isPresetPreview && defaultBg ? { filter: `drop-shadow(${defaultBg.dark} 0 60px)` } : undefined}
          src={previewSrc}
          alt="logo"
          fallback={getFallbackUrl(previewSrc)}
        />
        {!disabled && (
          <div className="hidden group-hover:flex absolute inset-0 bg-black bg-opacity-40 items-center justify-center gap-6 text-xs text-white cursor-pointer rounded-full">
            {replaceText}
          </div>
        )}
      </div>
    )

    const popoverContent = (
      <div className="relative">
        {showBg && (
          <>
            <div>背景</div>
            <div className="flex gap-4 mt-2 mb-4">
              {BG_LIST.map((item) => (
                <div
                  key={item.dark}
                  className={
                    'rounded-lg p-[10px] cursor-pointer border ' +
                    (defaultBg?.dark === item.dark
                      ? 'border-[#2563EB] bg-[#FAFCFF]'
                      : 'border-transparent')
                  }
                  onClick={() => handleChangeBg(item)}
                >
                  <div className="size-5 rounded-full" style={{ backgroundColor: item.dark }} />
                </div>
              ))}
            </div>
          </>
        )}
        <div>图标</div>
        <div className="flex flex-wrap gap-[10px] mt-2 mb-4">
          {showUpload && (
            <div className="rounded-lg">
              <Button
                shape="circle"
                style={{ backgroundColor: '#e6eefe', width: 40, height: 40, padding: 8 }}
                onClick={onSelectFile}
              >
                <PlusOutlined style={{ color: '#2563EB' }} />
              </Button>
            </div>
          )}
          {iconList.map((item) => (
            <Button
              key={item}
              className={
                'size-10 !ml-0 rounded-lg !p-3 hover:bg-[#F6F7F9] ' +
                (item === activePresetIcon ? 'border border-[#2563EB] bg-[#FAFCFF]' : '!border-none')
              }
              onClick={() => handleSelectIcon(item)}
            >
              <SafeImage
                className="size-[18px]"
                src={item}
                alt="icon"
                fallback={getFallbackUrl(item)}
              />
            </Button>
          ))}
        </div>
        <Button
          type="text"
          className="absolute right-0 top-0"
          icon={<CloseOutlined />}
          onClick={(event) => {
            event.stopPropagation()
            setPopoverVisible(false)
          }}
        />
      </div>
    )

    return (
      <>
        <Popover
          open={popoverVisible}
          onOpenChange={setPopoverVisible}
          placement="bottomLeft"
          trigger="click"
          styles={{ root: { width: 420 } }}
          content={popoverContent}
        >
          <span>{referenceContent}</span>
        </Popover>

        <CropperDialog
          ref={cropperRef}
          cropperDisabled={cropperDisabled}
          allowTypeList={allowTypeList}
          onUpload={onUpload}
          locale={locale}
          onConfirm={handleCropperConfirm}
        />
      </>
    )
  }
)

PresetIconPicker.displayName = 'PresetIconPicker'

export default PresetIconPicker
