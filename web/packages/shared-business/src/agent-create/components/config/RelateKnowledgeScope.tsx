import { CloseCircleFilled, DownOutlined } from '@ant-design/icons'
import { SafeImage, Search, SvgIcon } from '@km/shared-components-react'
import { Button, Checkbox, Empty, Modal, Popover, Spin, Tag, Typography } from 'antd'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useAgentCreateAdapter } from '../../adapters'
import type { KnowledgeScopeSetting, KnowledgeScopeTreeNode } from '../../adapters/types'
import { useAgentForm } from '../../hooks'
import { CollapsibleSection } from '../shared/CollapsibleSection'

const SPACE_KEY_PREFIX = 'space:'
const LIBRARY_KEY_PREFIX = 'library:'

type SelectedScopeItem = {
  id: string
  key: string
  type: 'space' | 'library'
  name: string
  parentName?: string
  icon?: string
}

function encodeScopeKey(type: 'space' | 'library', id: string): string {
  return `${type === 'space' ? SPACE_KEY_PREFIX : LIBRARY_KEY_PREFIX}${id}`
}

function buildSelectedKeys(setting?: KnowledgeScopeSetting): string[] {
  if (!setting) {
    return []
  }
  const spaceKeys = (setting.space_ids || []).map((id) => encodeScopeKey('space', String(id)))
  const libraryKeys = (setting.library_ids || []).map((id) => encodeScopeKey('library', String(id)))
  return [...spaceKeys, ...libraryKeys]
}

function parseSelectedKeys(keys: string[]): KnowledgeScopeSetting {
  const spaceIds: string[] = []
  const libraryIds: string[] = []
  const seenSpaces = new Set<string>()
  const seenLibraries = new Set<string>()

  for (const key of keys) {
    if (key.startsWith(SPACE_KEY_PREFIX)) {
      const id = key.slice(SPACE_KEY_PREFIX.length).trim()
      if (id && !seenSpaces.has(id)) {
        seenSpaces.add(id)
        spaceIds.push(id)
      }
    } else if (key.startsWith(LIBRARY_KEY_PREFIX)) {
      const id = key.slice(LIBRARY_KEY_PREFIX.length).trim()
      if (id && !seenLibraries.has(id)) {
        seenLibraries.add(id)
        libraryIds.push(id)
      }
    }
  }

  return {
    enable: spaceIds.length > 0 || libraryIds.length > 0,
    space_ids: spaceIds,
    library_ids: libraryIds,
    public_access: true
  }
}

export function RelateKnowledgeScope(): JSX.Element | null {
  const adapter = useAgentCreateAdapter()
  const t = adapter.t || ((key: string) => key)
  const { formData, updateKnowledgeScopeSetting } = useAgentForm()

  const [isModalOpen, setIsModalOpen] = useState(false)
  const [isLoading, setIsLoading] = useState(false)
  const [keyword, setKeyword] = useState('')
  const [treeNodes, setTreeNodes] = useState<KnowledgeScopeTreeNode[]>([])
  const [hasLoaded, setHasLoaded] = useState(false)
  const [draftCheckedKeys, setDraftCheckedKeys] = useState<string[]>([])
  const [activeSpaceId, setActiveSpaceId] = useState('')
  const [activeLibraryId, setActiveLibraryId] = useState('')
  const [popoverVisible, setPopoverVisible] = useState(false)

  const scopeSetting = formData.settings.knowledge_scope_setting
  const selectedSpaceIds = useMemo(
    () => (scopeSetting?.space_ids || []).map((id) => String(id)).filter(Boolean),
    [scopeSetting?.space_ids]
  )
  const selectedLibraryIds = useMemo(
    () => (scopeSetting?.library_ids || []).map((id) => String(id)).filter(Boolean),
    [scopeSetting?.library_ids]
  )
  const hasSelected = selectedSpaceIds.length > 0 || selectedLibraryIds.length > 0

  const loadTree = useCallback(async (): Promise<void> => {
    if (!adapter.loadKnowledgeScopeTree) {
      return
    }
    setIsLoading(true)
    try {
      const nodes = await adapter.loadKnowledgeScopeTree()
      setTreeNodes(Array.isArray(nodes) ? nodes : [])
      setHasLoaded(true)
    } finally {
      setIsLoading(false)
    }
  }, [adapter])

  // 已有绑定配置时静默加载一次名称映射，便于展示已选空间/知识库标题
  useEffect(() => {
    if (hasSelected && !hasLoaded && !isLoading && adapter.loadKnowledgeScopeTree) {
      void loadTree()
    }
  }, [hasSelected, hasLoaded, isLoading, adapter.loadKnowledgeScopeTree, loadTree])

  const nodeMetaMap = useMemo(() => {
    const spaceMap = new Map<string, { name: string; icon?: string }>()
    const libraryMap = new Map<string, { name: string; spaceName: string; icon?: string }>()
    for (const space of treeNodes) {
      const spaceId = String(space.id)
      spaceMap.set(spaceId, { name: space.name, icon: space.icon })
      for (const lib of space.children || []) {
        libraryMap.set(String(lib.id), {
          name: lib.name,
          spaceName: space.name,
          icon: lib.icon
        })
      }
    }
    return { spaceMap, libraryMap }
  }, [treeNodes])

  const selectedItems = useMemo<SelectedScopeItem[]>(() => {
    const items: SelectedScopeItem[] = []
    for (const spaceId of selectedSpaceIds) {
      const meta = nodeMetaMap.spaceMap.get(spaceId)
      items.push({
        id: spaceId,
        key: encodeScopeKey('space', spaceId),
        type: 'space',
        name: meta?.name || `#${spaceId}`,
        icon: meta?.icon
      })
    }
    for (const libId of selectedLibraryIds) {
      const meta = nodeMetaMap.libraryMap.get(libId)
      items.push({
        id: libId,
        key: encodeScopeKey('library', libId),
        type: 'library',
        name: meta?.name || `#${libId}`,
        parentName: meta?.spaceName,
        icon: meta?.icon
      })
    }
    return items
  }, [selectedSpaceIds, selectedLibraryIds, nodeMetaMap])

  // 左列空间：空间名或库名命中搜索即保留
  const filteredSpaces = useMemo(() => {
    const kw = keyword.trim().toLowerCase()
    if (!kw) {
      return treeNodes
    }
    return treeNodes.filter(
      (space) =>
        space.name.toLowerCase().includes(kw) ||
        (space.children || []).some((lib) => lib.name.toLowerCase().includes(kw))
    )
  }, [treeNodes, keyword])

  const activeSpace = useMemo(
    () => filteredSpaces.find((space) => String(space.id) === activeSpaceId) || filteredSpaces[0],
    [filteredSpaces, activeSpaceId]
  )

  // 弹窗内已选项（草稿态），用于左下角 Popover 明细
  const draftSelectedItems = useMemo<SelectedScopeItem[]>(() => {
    const items: SelectedScopeItem[] = []
    for (const space of treeNodes) {
      const spaceId = String(space.id)
      if (draftCheckedKeys.includes(encodeScopeKey('space', spaceId))) {
        items.push({
          id: spaceId,
          key: encodeScopeKey('space', spaceId),
          type: 'space',
          name: space.name,
          icon: space.icon
        })
      }
      for (const lib of space.children || []) {
        const libId = String(lib.id)
        if (draftCheckedKeys.includes(encodeScopeKey('library', libId))) {
          items.push({
            id: libId,
            key: encodeScopeKey('library', libId),
            type: 'library',
            name: lib.name,
            parentName: space.name,
            icon: lib.icon
          })
        }
      }
    }
    return items
  }, [treeNodes, draftCheckedKeys])

  // 右列知识库：空间名命中时显示全部，否则仅显示库名命中的项
  const activeLibraries = useMemo(() => {
    if (!activeSpace) {
      return []
    }
    const kw = keyword.trim().toLowerCase()
    const spaceMatched = !kw || activeSpace.name.toLowerCase().includes(kw)
    return (activeSpace.children || []).filter(
      (lib) => spaceMatched || lib.name.toLowerCase().includes(kw)
    )
  }, [activeSpace, keyword])

  const handleOpenModal = async (): Promise<void> => {
    setKeyword('')
    setActiveSpaceId('')
    setActiveLibraryId('')
    setDraftCheckedKeys(buildSelectedKeys(scopeSetting))
    setIsModalOpen(true)
    if (!hasLoaded) {
      await loadTree()
    }
  }

  // 勾选整个空间时，移除该空间下冗余的子库勾选（取消空间时子库不自动恢复，与原逻辑一致）
  const toggleSpace = (spaceId: string): void => {
    const key = encodeScopeKey('space', spaceId)
    setDraftCheckedKeys((prev) => {
      if (prev.includes(key)) {
        return prev.filter((k) => k !== key)
      }
      const space = treeNodes.find((s) => String(s.id) === spaceId)
      const libKeys = new Set(
        (space?.children || []).map((lib) => encodeScopeKey('library', String(lib.id)))
      )
      return [...prev.filter((k) => !libKeys.has(k)), key]
    })
  }

  // 整个空间已勾选时，其下子库禁止单独操作
  const toggleLibrary = (libId: string, spaceId: string): void => {
    const spaceKey = encodeScopeKey('space', spaceId)
    const key = encodeScopeKey('library', libId)
    setDraftCheckedKeys((prev) => {
      if (prev.includes(spaceKey)) {
        return prev
      }
      return prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]
    })
  }

  const handleConfirm = (): void => {
    const nextSetting = parseSelectedKeys(draftCheckedKeys)
    updateKnowledgeScopeSetting(nextSetting)
    setIsModalOpen(false)
  }

  const handleRemoveItem = (item: SelectedScopeItem): void => {
    const nextSpaces =
      item.type === 'space' ? selectedSpaceIds.filter((id) => id !== item.id) : selectedSpaceIds
    const nextLibraries =
      item.type === 'library'
        ? selectedLibraryIds.filter((id) => id !== item.id)
        : selectedLibraryIds
    updateKnowledgeScopeSetting({
      enable: nextSpaces.length > 0 || nextLibraries.length > 0,
      space_ids: nextSpaces,
      library_ids: nextLibraries,
      public_access: scopeSetting?.public_access ?? true
    })
  }

  // 弹窗内移除已选项（草稿态），同步取消勾选并联动展开态
  const handleRemoveDraftItem = (item: SelectedScopeItem): void => {
    setDraftCheckedKeys((prev) => prev.filter((k) => k !== item.key))
  }

  if (!adapter.loadKnowledgeScopeTree) {
    return null
  }

  return (
    <>
      <CollapsibleSection
        title={t('agent.relate_knowledge.title')}
        defaultExpanded={hasSelected}
        actions={
          <Button
            color="default"
            variant="link"
            className="px-0"
            aria-label={t('action.add')}
            onClick={() => void handleOpenModal()}
          >
            <SvgIcon name="plus" size={16} />
          </Button>
        }
      >
        <div className="text-xs text-[#9CA3AF] leading-5 mb-2">
          {t('agent.relate_knowledge.tip')}
        </div>
        {selectedItems.length > 0 && (
          <div className="flex flex-col gap-2">
            {selectedItems.map((item) => (
              <div
                key={item.key}
                className="h-14 flex items-center justify-between gap-2.5 px-2 rounded-xl bg-white hover:bg-[#F5F5F7]"
              >
                <div className="flex items-center gap-2 min-w-0 flex-1">
                  <SafeImage
                    src={item.icon}
                    kind={item.type === 'space' ? 'space' : 'knowledge'}
                    className="size-5 flex-none"
                    alt=""
                  />
                  <Typography.Text
                    ellipsis={{
                      tooltip: item.parentName ? `${item.parentName} / ${item.name}` : item.name
                    }}
                    className="text-sm text-[#1D1E1F] min-w-0"
                  >
                    {item.parentName ? `${item.parentName} / ${item.name}` : item.name}
                  </Typography.Text>
                  <Tag className="mr-0 text-xs flex-none">
                    {item.type === 'space'
                      ? t('agent.relate_knowledge.space_tag')
                      : t('agent.relate_knowledge.library_tag')}
                  </Tag>
                </div>
                <Button
                  type="text"
                  size="small"
                  onClick={() => handleRemoveItem(item)}
                  aria-label={t('agent.delete')}
                >
                  <SvgIcon name="reduce-one" size={14} className="text-[#9CA3AF]" />
                </Button>
              </div>
            ))}
          </div>
        )}
      </CollapsibleSection>

      <Modal
        open={isModalOpen}
        title={t('agent.relate_knowledge.modal_title')}
        width={720}
        destroyOnHidden
        onCancel={() => setIsModalOpen(false)}
        footer={
          <div className="flex items-center justify-between gap-2">
            <div>
              {draftSelectedItems.length > 0 && (
                <Popover
                  open={popoverVisible}
                  onOpenChange={setPopoverVisible}
                  trigger="click"
                  placement="topLeft"
                  overlayClassName="!p-0"
                  overlayStyle={{ width: 360 }}
                  content={
                    <div>
                      <div className="h-8 px-2 flex items-center gap-1 justify-between">
                        <span className="text-sm text-secondary">
                          {t('agent.relate_knowledge.selected_simple_count').replace(
                            '{count}',
                            String(draftSelectedItems.length)
                          )}
                        </span>
                        <div
                          className="size-3 text-secondary flex items-center justify-center rounded cursor-pointer hover:bg-[#F2F3F5]"
                          onClick={() => setPopoverVisible(false)}
                        >
                          <CloseCircleFilled />
                        </div>
                      </div>
                      <div className="space-y-1 max-h-80 overflow-y-auto">
                        {draftSelectedItems.map((item) => (
                          <div
                            key={item.key}
                            className="h-8 px-2 rounded flex items-center gap-2 text-secondary hover:bg-[#F2F3F5] cursor-pointer group overflow-hidden"
                          >
                            <SafeImage
                              src={item.icon}
                              kind={item.type === 'space' ? 'space' : 'knowledge'}
                              className="size-4"
                              alt=""
                            />
                            <Typography.Text
                              ellipsis={{ tooltip: item.name }}
                              className="flex-1 text-sm text-[#1D1E1F]"
                            >
                              {item.name}
                            </Typography.Text>
                            <CloseCircleFilled
                              className="text-[#999] cursor-pointer hover:text-[#333]"
                              onClick={() => handleRemoveDraftItem(item)}
                            />
                          </div>
                        ))}
                      </div>
                    </div>
                  }
                >
                  <div
                    className={`h-8 px-2 rounded flex items-center gap-1 cursor-pointer ${
                      popoverVisible ? 'bg-[#F2F3F5]' : 'hover:bg-[#F2F3F5]'
                    }`}
                  >
                    <span className="text-sm">
                      {t('agent.relate_knowledge.selected_simple_count').replace(
                        '{count}',
                        String(draftSelectedItems.length)
                      )}
                    </span>
                    <DownOutlined className={`${popoverVisible ? 'rotate-180' : ''} text-xs`} />
                  </div>
                </Popover>
              )}
            </div>
            <div>
              <Button onClick={() => setIsModalOpen(false)}>{t('action.cancel')}</Button>
              <Button type="primary" onClick={handleConfirm} className="ml-2">
                {t('action.confirm')}
              </Button>
            </div>
          </div>
        }
      >
        <div className="flex flex-col gap-2 pt-1">
          <div className="flex justify-end">
            <div className="w-[240px]">
              <Search
                value={keyword}
                onDebouncedChange={setKeyword}
                placeholder={t('agent.relate_knowledge.search_placeholder')}
                mode="expanded"
              />
            </div>
          </div>
          <div className="flex h-[420px] overflow-hidden rounded-lg border border-[#EBEEF5]">
            {/* 空间列 */}
            <div className="w-[240px] shrink-0 flex flex-col overflow-hidden border-r border-[#EBEEF5]">
              <div className="h-9 px-4 flex items-center text-sm text-secondary shrink-0">
                {t('agent.relate_knowledge.space_label')}
              </div>
              <div className="flex-1 px-2 space-y-1 overflow-y-auto">
                {isLoading ? (
                  <div className="flex justify-center py-4">
                    <Spin />
                  </div>
                ) : filteredSpaces.length === 0 ? (
                  <Empty description={t('agent.relate_knowledge.empty')} />
                ) : (
                  filteredSpaces.map((space) => {
                    const spaceId = String(space.id)
                    const isActive = activeSpace && String(activeSpace.id) === spaceId
                    const isChecked = draftCheckedKeys.includes(encodeScopeKey('space', spaceId))
                    return (
                      <div
                        key={spaceId}
                        className={`h-9 flex items-center gap-2 px-2 mb-1 rounded cursor-pointer ${
                          isActive ? 'bg-[#EDF3FF]' : 'hover:bg-[#F2F3F5]'
                        }`}
                        onClick={() => {
                          setActiveSpaceId(spaceId)
                          setActiveLibraryId('')
                        }}
                      >
                        <span onClick={(e) => e.stopPropagation()}>
                          <Checkbox checked={isChecked} onChange={() => toggleSpace(spaceId)} />
                        </span>
                        <SafeImage
                          src={space.icon}
                          kind="space"
                          className="size-5 shrink-0"
                          alt=""
                        />
                        <Typography.Text
                          ellipsis={{ tooltip: space.name }}
                          className={`flex-1 min-w-0 text-sm ${
                            isActive ? 'text-[#2563EB]' : 'text-[#1D1E1F]'
                          }`}
                        >
                          {space.name}
                        </Typography.Text>
                        {isActive && (
                          <SvgIcon name="right" size={12} className="shrink-0 text-[#999]" />
                        )}
                      </div>
                    )
                  })
                )}
              </div>
            </div>
            {/* 知识库列 */}
            <div className="flex-1 flex flex-col overflow-hidden">
              <div className="h-9 px-4 flex items-center text-sm text-secondary shrink-0">
                {t('agent.relate_knowledge.library_label')}
              </div>
              <div className="flex-1 px-2 space-y-1 overflow-y-auto">
                {isLoading ? (
                  <div className="flex justify-center py-4">
                    <Spin />
                  </div>
                ) : !activeSpace || activeLibraries.length === 0 ? (
                  <Empty description={t('agent.relate_knowledge.empty')} />
                ) : (
                  activeLibraries.map((lib) => {
                    const libId = String(lib.id)
                    const spaceId = String(activeSpace.id)
                    const spaceChecked = draftCheckedKeys.includes(encodeScopeKey('space', spaceId))
                    const libChecked = draftCheckedKeys.includes(encodeScopeKey('library', libId))
                    const isLibActive = libId === activeLibraryId
                    return (
                      <div
                        key={libId}
                        className={`h-9 flex items-center gap-2 px-2 mb-1 rounded cursor-pointer ${
                          isLibActive ? 'bg-[#EDF3FF]' : 'hover:bg-[#F2F3F5]'
                        }`}
                        onClick={() => setActiveLibraryId(libId)}
                      >
                        <span onClick={(e) => e.stopPropagation()}>
                          <Checkbox
                            checked={libChecked}
                            disabled={spaceChecked}
                            onChange={() => toggleLibrary(libId, spaceId)}
                          />
                        </span>
                        <SafeImage
                          src={lib.icon}
                          kind="knowledge"
                          className="size-5 shrink-0"
                          alt=""
                        />
                        <Typography.Text
                          ellipsis={{ tooltip: lib.name }}
                          className={`flex-1 min-w-0 text-sm ${
                            isLibActive ? 'text-[#2563EB]' : 'text-[#373A3D]'
                          }`}
                        >
                          {lib.name}
                        </Typography.Text>
                        {spaceChecked ? (
                          <span className="text-xs text-[#9CA3AF] shrink-0">
                            {t('agent.relate_knowledge.included_by_space')}
                          </span>
                        ) : (
                          isLibActive && (
                            <SvgIcon name="right" size={12} className="shrink-0 text-[#999]" />
                          )
                        )}
                      </div>
                    )
                  })
                )}
              </div>
            </div>
          </div>
        </div>
      </Modal>
    </>
  )
}

export default RelateKnowledgeScope
