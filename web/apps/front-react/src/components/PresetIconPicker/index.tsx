import { forwardRef } from 'react'
import {
  PresetIconPicker as PresetIconPickerBase,
  type PresetIconPickerProps as BaseProps,
  type PresetIconPickerRef,
} from '@km/shared-components-react'
import { buildPreviewUrl } from '@/utils/preview'
import uploadApi from '@/api/modules/upload'
import { img_host } from '@/utils/config'
import { t } from '@/locales'

export type PresetIconPickerProps = Omit<BaseProps, 'iconBaseUrl' | 'onUpload' | 'locale'>
export type { PresetIconPickerRef }

const defaultLocale = {
  imageValidator: t('form.image_validator'),
  sizeLimit: t('file.size_limit'),
  uploadFailed: t('action.save_failed'),
  cancel: t('action.cancel'),
  reset: t('action.reset'),
  confirm: t('action.confirm'),
  reupload: t('action.reupload'),
  preview: t('action.preview'),
}

export const PresetIconPicker = forwardRef<PresetIconPickerRef, PresetIconPickerProps>(
  (props, ref) => {
    const handleUpload = async (file: File) => {
      const res = await uploadApi.upload(file)
      return {
        url: buildPreviewUrl(res.data?.preview_key) ?? '',
        preview_key: res.data?.preview_key,
      }
    }

    return (
      <PresetIconPickerBase
        ref={ref}
        iconBaseUrl={img_host}
        onUpload={handleUpload}
        locale={defaultLocale}
        replaceText={t('action.replace')}
        {...props}
      />
    )
  }
)

PresetIconPicker.displayName = 'PresetIconPicker'

export default PresetIconPicker
