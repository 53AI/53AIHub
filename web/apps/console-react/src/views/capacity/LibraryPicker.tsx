import { useEffect, useMemo, useState } from 'react'
import { Button, Checkbox, Empty, Input, Modal, Segmented, Tag } from 'antd'
import { SearchOutlined } from '@ant-design/icons'
import { t } from '@/locales'
import type { StorageLibraryUsage } from '@/api/modules/storage'

type PickerTab = 'recent' | 'team'

interface SpaceGroup {
  key: string
  name: string
  isPersonal: boolean
  libraries: StorageLibraryUsage[]
}

interface LibraryPickerProps {
  open: boolean
  libraries: StorageLibraryUsage[]
  value: string[]
  onCancel: () => void
  onConfirm: (value: string[]) => void
}

/** 知识库选择弹窗：左侧按空间分组，右侧为该空间下的知识库多选。个人知识库作为独立分组置顶。 */
export function LibraryPicker({ open, libraries, value, onCancel, onConfirm }: LibraryPickerProps) {
  const [tab, setTab] = useState<PickerTab>('team')
  const [activeGroup, setActiveGroup] = useState<string>('')
  const [keyword, setKeyword] = useState('')
  const [checked, setChecked] = useState<string[]>(value)

  // 每次打开时以外部值为准，避免残留上次的选择
  useEffect(() => {
    if (open) {
      setChecked(value)
      setKeyword('')
      setTab('team')
      setActiveGroup('')
    }
  }, [open, value])

  const recentLibraries = useMemo(
    () => [...libraries].sort((a, b) => (b.used_bytes || 0) - (a.used_bytes || 0)).slice(0, 10),
    [libraries],
  )

  const groups = useMemo<SpaceGroup[]>(() => {
    const personal: StorageLibraryUsage[] = []
    const bySpace = new Map<string, SpaceGroup>()
    libraries.forEach(item => {
      if (item.is_personal) {
        personal.push(item)
        return
      }
      const key = String(item.space_id || '0')
      if (!bySpace.has(key)) {
        bySpace.set(key, {
          key,
          name: item.space_name || t('capacity.space_unnamed'),
          isPersonal: false,
          libraries: [],
        })
      }
      bySpace.get(key)!.libraries.push(item)
    })
    const result: SpaceGroup[] = []
    if (personal.length > 0) {
      result.push({
        key: 'personal',
        name: t('capacity.picker_personal_group'),
        isPersonal: true,
        libraries: personal,
      })
    }
    Array.from(bySpace.values())
      .sort((a, b) => b.libraries.length - a.libraries.length)
      .forEach(group => {
        result.push(group)
      })
    return result
  }, [libraries])

  const currentKey = activeGroup || groups[0]?.key || ''
  const currentGroup = groups.find(group => group.key === currentKey)

  const currentLibraries = useMemo(() => {
    const source = tab === 'recent' ? recentLibraries : currentGroup?.libraries || []
    const kw = keyword.trim().toLowerCase()
    if (!kw) return source
    return source.filter(item => item.name.toLowerCase().includes(kw))
  }, [tab, recentLibraries, currentGroup, keyword])

  const toggle = (libraryID: string, checkedNow: boolean) => {
    setChecked(prev =>
      checkedNow ? Array.from(new Set([...prev, libraryID])) : prev.filter(id => id !== libraryID),
    )
  }

  return (
    <Modal
      open={open}
      title={t('capacity.picker_title')}
      width={720}
      onCancel={onCancel}
      destroyOnHidden
      footer={
        <div className="flex items-center justify-between">
          <span className="text-[13px] text-[#8c8c8c]">
            {t('capacity.picker_selected', { count: checked.length })}
          </span>
          <span className="space-x-2">
            <Button onClick={onCancel}>{t('capacity.picker_cancel')}</Button>
            <Button type="primary" onClick={() => onConfirm(checked)}>
              {t('capacity.picker_confirm')}
            </Button>
          </span>
        </div>
      }
    >
      <div className="mb-3 flex items-center justify-between">
        <Segmented
          value={tab}
          onChange={v => setTab(v as PickerTab)}
          options={[
            { value: 'recent', label: t('capacity.picker_tab_recent') },
            { value: 'team', label: t('capacity.picker_tab_team') },
          ]}
        />
        <Input
          allowClear
          value={keyword}
          onChange={e => setKeyword(e.target.value)}
          prefix={<SearchOutlined />}
          placeholder={t('capacity.picker_search')}
          className="w-[240px]"
        />
      </div>
      <div className="flex h-[360px] gap-3">
        <div className="w-[220px] shrink-0 overflow-y-auto rounded-lg border border-[#f0f0f0] p-2">
          {groups.length === 0 && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} />}
          {groups.map(group => (
            <div
              key={group.key}
              onClick={() => tab === 'team' && setActiveGroup(group.key)}
              className={`mb-1 truncate rounded-md px-3 py-2 text-[13px] ${
                tab === 'team' && group.key === currentKey
                  ? 'cursor-pointer bg-[#e8f1ff] text-[#1677ff]'
                  : 'cursor-pointer hover:bg-[#f5f5f5]'
              } ${tab === 'recent' ? 'opacity-50' : ''}`}
              title={group.name}
            >
              {group.name}
              <span className="ml-1 text-[#bfbfbf]">({group.libraries.length})</span>
            </div>
          ))}
        </div>
        <div className="flex-1 overflow-y-auto rounded-lg border border-[#f0f0f0] p-3">
          {currentLibraries.length === 0 ? (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('capacity.picker_empty')} />
          ) : (
            currentLibraries.map(item => (
              <div
                key={item.library_id}
                className="mb-1 flex items-center gap-2 rounded-md px-2 py-1.5 hover:bg-[#fafafa]"
              >
                <Checkbox
                  checked={checked.includes(item.library_id)}
                  onChange={e => toggle(item.library_id, e.target.checked)}
                >
                  <span className="text-[13px]">{item.name}</span>
                </Checkbox>
                {item.is_personal && (
                  <Tag color="purple" className="mr-0">
                    {t('capacity.personal')}
                  </Tag>
                )}
              </div>
            ))
          )}
        </div>
      </div>
    </Modal>
  )
}

interface LibraryPickerFieldProps {
  value?: string[]
  onChange?: (value: string[]) => void
  libraries: StorageLibraryUsage[]
}

/** 表单字段：点击打开知识库选择弹窗，回填已选知识库标签。符合 Form.Item 的 value/onChange 约定。 */
export function LibraryPickerField({ value = [], onChange, libraries }: LibraryPickerFieldProps) {
  const [open, setOpen] = useState(false)

  const selected = useMemo(() => {
    const map = new Map<string, StorageLibraryUsage>()
    libraries.forEach(item => {
      map.set(item.library_id, item)
    })
    return value.map(id => map.get(id)).filter((item): item is StorageLibraryUsage => Boolean(item))
  }, [value, libraries])

  return (
    <>
      <div
        onClick={() => setOpen(true)}
        className="flex min-h-[36px] cursor-pointer flex-wrap items-center gap-1 rounded-md border border-[#d9d9d9] px-2 py-1 hover:border-[#4096ff]"
      >
        {selected.length === 0 ? (
          <span className="text-[13px] text-[#bfbfbf]">{t('capacity.picker_placeholder')}</span>
        ) : (
          selected.map(item => (
            <Tag
              key={item.library_id}
              closable
              onClose={e => {
                e.stopPropagation()
                onChange?.(value.filter(id => id !== item.library_id))
              }}
            >
              {item.name}
            </Tag>
          ))
        )}
      </div>
      <LibraryPicker
        open={open}
        libraries={libraries}
        value={value}
        onCancel={() => setOpen(false)}
        onConfirm={next => {
          onChange?.(next)
          setOpen(false)
        }}
      />
    </>
  )
}

export default LibraryPicker
