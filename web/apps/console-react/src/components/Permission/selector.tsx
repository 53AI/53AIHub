import { Button } from 'antd'
import { Dropdown } from '@km/shared-components-react'
import { DownOutlined } from '@ant-design/icons'
import { useCallback, useMemo } from 'react'
import { useT } from '@/locales/useT'
import { PERMISSION_TYPE, RESOURCE_TYPE, type PermissionType, type ResourceType } from './constant'

export interface PermissionSelectorProps {
  value?: string | number
  onChange?: (value: PermissionType) => void
  onSelect?: (value: PermissionType) => void
  resourceType?: ResourceType
  link?: boolean
  buttonType?: 'default' | 'primary' | 'dashed' | 'link' | 'text'
  inherit?: boolean
  none?: boolean
  remove?: boolean
  /** 在菜单顶部显示“未选择”项，点击后触发 onUnselected（用于删除该维度权限记录） */
  unselected?: boolean
  /** 点击“未选择”项时触发 */
  onUnselected?: () => void
  disabled?: boolean
  /** 无值时展示的占位文案（如“未选择”） */
  placeholder?: string
  /** 是否将弹出层传送至 body，默认 true */
  teleported?: boolean
  /** 弹出层挂载位置 */
  appendTo?: string | HTMLElement
}

interface RoleItem {
  title: string
  value: PermissionType
  desc?: string
  color?: string
}

export function PermissionSelector({
  value = '',
  onChange,
  onSelect,
  resourceType = RESOURCE_TYPE.space,
  link = true,
  buttonType = 'default',
  inherit = false,
  none = false,
  remove = false,
  unselected = false,
  onUnselected,
  disabled = false,
  placeholder,
  teleported = true,
  appendTo = 'body',
}: PermissionSelectorProps) {
  // useT 绑定当前 locale，语言切换时返回新的 t，保证 useMemo 内文案同步更新
  const t = useT()

  // Role options
  const roleOptions = useMemo(() => {
    const inheritLabel = resourceType === RESOURCE_TYPE.space ? t('permission.inherit_space') : t('permission.inherit_upper')
    let options: RoleItem[] = [
      {
        title: inheritLabel,
        desc: inheritLabel,
        value: PERMISSION_TYPE.inherit,
      },
      { title: t('permission.manage'), desc: t('permission.manage_desc'), value: PERMISSION_TYPE.manage },
      { title: t('permission.edit_all'), desc: t('permission.edit_all_desc'), value: PERMISSION_TYPE.edit_all },
      { title: t('permission.edit_knowledge'), desc: t('permission.edit_knowledge_desc'), value: PERMISSION_TYPE.edit_knowledge },
      { title: t('permission.view_export'), desc: t('permission.view_export_desc'), value: PERMISSION_TYPE.view_and_export },
      { title: t('permission.viewer'), desc: t('permission.viewer_desc'), value: PERMISSION_TYPE.viewer },
      { title: t('permission.none'), desc: t('permission.none_desc'), value: PERMISSION_TYPE.none },
      { title: t('permission.remove'), value: PERMISSION_TYPE.remove },
    ]

    if (!inherit) {
      options = options.filter((o) => o.value !== PERMISSION_TYPE.inherit)
    }
    if (!none) {
      options = options.filter((o) => o.value !== PERMISSION_TYPE.none)
    }
    if (!remove) {
      options = options.filter((o) => o.value !== PERMISSION_TYPE.remove)
    }
    // Wiki 资源不支持“可编辑知识&语料”权限
    if (resourceType === RESOURCE_TYPE.wiki) {
      options = options.filter((o) => o.value !== PERMISSION_TYPE.edit_all)
    }

    // Set color for remove/none options
    const removeOption = options.find((o) => o.value === PERMISSION_TYPE.remove)
    const noneOption = options.find((o) => o.value === PERMISSION_TYPE.none)

    if (removeOption) {
      removeOption.color = '#FA5151'
    } else if (noneOption) {
      noneOption.color = '#FA5151'
    }

    return options
  }, [resourceType, inherit, none, remove, t])

  // Display label
  const displayLabel = useMemo(() => {
    if (value === undefined || value === null || value === '') {
      return placeholder || ''
    }
    return roleOptions.find((o) => o.value === value)?.title || ''
  }, [roleOptions, value, placeholder])

  // Handle select
  // 必须用 useCallback 稳定引用并纳入 menuItems 依赖：
  // 否则 menuItems 中的 onClick 会闭包住旧的 onChange/onSelect，
  // 父组件重渲染（回调引用变化）而 value 未变时，点击仍会调用过期回调
  const handleSelect = useCallback(
    (item: RoleItem) => {
      onChange?.(item.value)
      onSelect?.(item.value)
    },
    [onChange, onSelect],
  )

  // Dropdown menu items
  const menuItems = useMemo(() => {
    const items: any[] = []

    roleOptions.forEach((opt, index) => {
      if (opt.color) {
        items.push({ type: 'divider', key: `divider-${index}` })
      }
      items.push({
        key: opt.value.toString(),
        label: (
          <div
            className={`relative px-3 py-2 rounded hover:bg-[#2563EB14] text-left ${
              value === opt.value ? 'bg-[#2563EB14]' : ''
            }`}
          >
            {/* 左侧选中指示条 */}
            {value === opt.value && (
              <div className="absolute top-1/2 left-0 -translate-y-1/2 w-1 h-4 rounded-full bg-[#2563EB]" />
            )}
            <div
              className="text-sm"
              style={{ color: opt.color || '#1D1E1F' }}
            >
              {opt.title}
            </div>
            {opt.desc && <div className="text-xs text-hint">{opt.desc}</div>}
          </div>
        ),
        onClick: () => handleSelect(opt),
      })
    })

    // 底部“未选择”项：用于清除该维度的权限记录
    if (unselected) {
      const isEmptyValue = value === undefined || value === null || value === ''
      items.push({
        key: 'permission-unselected',
        label: (
          <div
            className={`relative px-3 py-2 rounded hover:bg-[#2563EB14] text-left ${
              isEmptyValue ? 'bg-[#2563EB14]' : ''
            }`}
          >
            {/* 左侧选中指示条 */}
            {isEmptyValue && (
              <div className="absolute top-1/2 left-0 -translate-y-1/2 w-1 h-4 rounded-full bg-[#2563EB]" />
            )}
            <div className="text-sm" >
              {placeholder || t('permission.unselected')}
            </div>
            <div className="text-xs text-hint">{t('permission.inherit_note')}</div>
          </div>
        ),
        onClick: () => onUnselected?.(),
      })
    }

    return items
  }, [roleOptions, value, unselected, onUnselected, placeholder, handleSelect, t])

  // 获取 getPopupContainer 配置
  const getPopupContainer = useMemo(() => {
    if (!teleported) {
      return (triggerNode: HTMLElement) => triggerNode.parentNode as HTMLElement
    }
    if (typeof appendTo === 'string') {
      return () => document.querySelector(appendTo) || document.body
    }
    if (appendTo instanceof HTMLElement) {
      return () => appendTo
    }
    return undefined
  }, [teleported, appendTo])

  return (
    <Dropdown
      menu={{ items: menuItems }}
      disabled={disabled}
      trigger={['click']}
      placement="bottomRight"
      getPopupContainer={getPopupContainer}
      classNames={{
        item: '!p-0'
      }}
    >
      <Button type={link ? 'link' : buttonType} disabled={disabled}>
        <span className="text-sm">{displayLabel}</span>
        {!disabled && <DownOutlined className="ml-1" />}
      </Button>
    </Dropdown>
  )
}

export default PermissionSelector
