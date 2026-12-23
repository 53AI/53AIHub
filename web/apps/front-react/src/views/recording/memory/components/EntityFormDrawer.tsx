import { PlusOutlined } from '@ant-design/icons';
import { Button, Drawer, Form, Input, Select, message } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { SvgIcon } from '@km/shared-components-react';
import recordingApi from '@/api/modules/recording';
import type {
  RecordingMemoryEntityDetail,
  RecordingMemoryEntityItem,
  RecordingMemoryEntitySchemas,
  RecordingMemoryEntityType,
} from '@/api/modules/recording/types';
import { factEntityTypeLabel, formatSourceFile, isEnumAttribute } from './utils';
import { RelationPickerModal } from './RelationPickerModal';
import { t } from '@/locales';

// 记忆编辑：顶部维护实体身份和摘要，下方仅管理独立关联。
// 选择/移除关联先在本地暂存，保存时统一提交 relations.related；事实在详情页只读查看。
export function EntityFormDrawer({
  mode,
  open,
  entity,
  schema,
  onClose,
  onSaved,
}: {
  mode: 'edit' | 'add'
  open: boolean
  entity: RecordingMemoryEntityDetail | null
  schema: RecordingMemoryEntitySchemas
  onClose: () => void
  onSaved: () => void
}) {
  const [form] = Form.useForm()
  // add 模式下默认选 schema 第一个类型；edit 模式用实体自身的类型；初次渲染 schema 还没拿到时回落 'person'。
  const [entityType, setEntityType] = useState<RecordingMemoryEntityType>(
    entity?.entity_type ?? schema[0]?.type ?? 'person',
  )
  const [currentEntity, setCurrentEntity] = useState<RecordingMemoryEntityDetail | null>(entity)
  const [saving, setSaving] = useState(false)
  // 新增和移除的记忆连接保存时作为 relations.related 一次性提交；不写入 facts。
  const [relationModalOpen, setRelationModalOpen] = useState(false)
  const [stagedPickedEntities, setStagedPickedEntities] = useState<RecordingMemoryEntityItem[]>([])
  const [removedAssociationIds, setRemovedAssociationIds] = useState<Array<string | number>>([])
  // 是否打开过抽屉:关闭时只在"打开过→关闭"的转换里清空 form,
  // 避免首次挂载(open=false、表单尚未连接)就调 form 方法触发 antd 的 unhooked 警告。
  const hasOpenedRef = useRef(false)

  // 打开时同步外部 entity / 重置 form;关闭后清空,避免下次打开看到上次残留输入。
  // 暂存区(stagedPickedEntities / removedAssociationIds)在两种模式下都要清空:
  //   - edit:防止上次打开残留的暂存项污染下一次编辑;新 currentEntity 已就位,旧暂存项已无意义。
  //   - add:同上,且 add 模式不会产生移除项,但保险起见也清。
  // 【bug 修复】form 实例挂在常驻的 EntityFormDrawer 上,destroyOnHidden 只销毁字段组件、
  // 不清 form store;而 setFieldsValue 内部是深合并(@rc-component/form useForm#setFieldsValue
  // 走 set.merge)而非整体替换。于是"先编辑属性有值的实体 A,再编辑属性为空(或缺字段)的
  // 实体 B"时,B 的属性框会残留 A 的旧值,保存时残留值还会被当成 B 的变更提交。
  // 因此 edit 分支必须先 resetFields() 把 store 整体清空再回填;关闭时也清一次,
  // 让下次打开瞬间字段挂载读到的就是干净 store,不闪现旧值。
  useEffect(() => {
    if (!open) {
      // 关闭动画期间字段仍挂载(form 仍 connected),此时清 store 不会有 unhooked 警告。
      if (hasOpenedRef.current) form.resetFields()
      return
    }
    hasOpenedRef.current = true
    if (mode === 'edit' && entity) {
      // 先整体重置再回填:resetFields 把 store 替换回 initialValues(本组件未设置,即全空),
      // 之后 setFieldsValue 的深合并基准是空 store,不会带上一个实体的残留属性。
      form.resetFields()
      form.setFieldsValue({
        canonical_name: entity.canonical_name,
        summary: entity.summary,
        attributes: entity.attributes ?? {},
      })
      setEntityType(entity.entity_type)
      setCurrentEntity(entity)
      setStagedPickedEntities([])
      setRemovedAssociationIds([])
    } else {
      form.resetFields()
      // 添加模式:默认选 schema 第一个类型;而不是写死 'person',后端 schema 调整类型顺序/新增类型时无需发版。
      const firstType = schema[0]?.type ?? 'person'
      setEntityType(firstType)
      setCurrentEntity(null)
      setStagedPickedEntities([])
      setRemovedAssociationIds([])
    }
  }, [open, mode, entity, form])

  const attributeDefs = (schema.find((s) => s.type === entityType)?.attributes ?? []).map((def) => ({
    key: def.key,
    label: def.label,
    options: isEnumAttribute(def.values) ? def.values : undefined,
  }))

  const onSubmit = async () => {
    const values = await form.validateFields()
    if (
      mode === 'edit' && currentEntity &&
      (removedAssociationIds.length > 0 || stagedPickedEntities.length > 0) &&
      currentEntity.associated_memories === undefined
    ) {
      message.error('当前后端未返回完整关联列表，无法安全更新关联，请刷新后重试')
      return
    }
    setSaving(true)
    try {
      if (mode === 'edit' && currentEntity) {
        const changedAttributes = Object.fromEntries(
          Object.entries(values.attributes || {}).filter(([key, value]) => value !== currentEntity.attributes[key]),
        ) as Record<string, string>
        const hasRelationChanges = removedAssociationIds.length > 0 || stagedPickedEntities.length > 0
        const relatedIds = [...new Set([
          ...(currentEntity.associated_memories ?? [])
            .filter((item) => item.editable !== false && !removedAssociationIds.includes(item.id))
            .map((item) => String(item.id)),
          ...stagedPickedEntities.map((item) => String(item.id)),
        ])]
        const detail = await recordingApi.updateMemoryEntity(currentEntity.id, {
          canonical_name: values.canonical_name,
          summary: values.summary,
          attributes: Object.keys(changedAttributes).length ? changedAttributes : undefined,
          relations: hasRelationChanges ? [{ relation_type: 'related', related_entity_ids: relatedIds }] : undefined,
        })
        setCurrentEntity(detail)
        message.success('记忆已保存')
        onSaved?.()
        onClose()
      } else {
        // 关联写入独立关系表，不新增人工事实。
        const created = await recordingApi.createMemoryEntity({
          entity_type: entityType,
          canonical_name: values.canonical_name,
          summary: values.summary || undefined,
          attributes: values.attributes,
          relations: stagedPickedEntities.length
            ? [{ relation_type: 'related', related_entity_ids: stagedPickedEntities.map((item) => String(item.id)) }]
            : undefined,
        })
        setCurrentEntity(created)
        message.success(stagedPickedEntities.length > 0 ? t('memory.add_with_relations_success') : t('memory.add_success'))
        onSaved?.()
        onClose()
      }
    } catch {
      // createMemoryEntity / updateMemoryEntity 已通过 service.X().catch(handleError)
      // 在 API 层弹过 message；这里只做 saving 重置,不再二次提示。
    } finally {
      setSaving(false)
    }
  }

  // 移除关联只修改连接关系，不删除来源事实。
  const handleRemoveAssociation = (id: string | number) => {
    setRemovedAssociationIds((prev) => (prev.includes(id) ? prev : [...prev, id]))
  }

  // 关联选取只暂存实体 ID，保存时写入 relations.related，绝不生成事实。
  const handlePickRelations = (picked: RecordingMemoryEntityItem[]) => {
    if (picked.length === 0) return
    setStagedPickedEntities((prev) => {
      const existing = new Set(prev.map((p) => p.id))
      const additions = picked.filter((p) => !existing.has(p.id))
      if (additions.length === 0) return prev
      return [...prev, ...additions]
    })
    message.success(t('memory.picked_relation_saved', { n: picked.length }))
  }

  // 类型 chip 选项从 schema 派生,后端 schema 增减类型时前端无需发版。
  // 编辑模式 entity_type 不允许修改,所以这里只用作「添加模式」的可选列表。
  const typeChipOptions: Array<{ key: RecordingMemoryEntityType; label: string }> = schema.map((s) => ({
    key: s.type,
    label: s.label,
  }))

  return (
    <Drawer
      width={620}
      placement="right"
      open={open}
      onClose={onClose}
      title={mode === 'edit' ? '编辑记忆' : '添加记忆'}
      destroyOnHidden
      footer={
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>取消</Button>
          <Button type="primary" loading={saving} onClick={onSubmit}>保存</Button>
        </div>
      }
    >
      <Form
        form={form}
        layout="vertical"
        className="pb-5"
        requiredMark={(label, info) => (
          <>
            {label}
            {info.required && <span style={{ color: '#ff4d4f', marginLeft: 4 }}>*</span>}
          </>
        )}
      >
        <h3 className="mb-4 text-base font-medium text-primary">记忆</h3>
        <Form.Item label="记忆类型">
          <div className="flex flex-wrap gap-2">
            {typeChipOptions.map((opt) => {
              const isSelected = entityType === opt.key
              const isLocked = mode === 'edit'
              return (
              <button
                type="button"
                key={opt.key}
                disabled={isLocked}
                onClick={() => {
                  setEntityType(opt.key)
                  // 切换类型时清空 attributes, 避免上一个类型的属性残留到新类型的字段里。
                  form.resetFields(['attributes'])
                }}
                className={`flex items-center gap-1.5 rounded-md border px-3 py-1.5 text-sm transition-colors ${
                  isSelected
                    ? isLocked
                      // 编辑模式 + 选中态:用更深一点的蓝色边框 + 灰色背景,与未选中态有视觉差距。
                      ? 'border-blue-300 bg-blue-50 text-theme cursor-not-allowed'
                      : 'border-blue-300 bg-blue-50 text-theme'
                    : isLocked
                      // 编辑模式 + 未选中:整体灰化,鼠标移上去也不变色,提示"不可改"。
                      ? 'border-slate-200 bg-white text-slate-200 cursor-not-allowed hover:border-slate-200'
                      : 'border-slate-200 bg-white text-primary hover:border-slate-300'
                }`}
              >
                {opt.label}
                <span className={isSelected ? 'text-theme' : 'text-slate-200'}>
                  <SvgIcon name={isSelected ? 'check-one-filled' : 'check-round'}></SvgIcon>
                </span>
              </button>
              )
            })}
          </div>
        </Form.Item>
        <Form.Item label="名称" name="canonical_name" rules={[{ required: true, message: '请输入实体名称' }]}>
          <Input maxLength={50} showCount placeholder="如:张智伟" />
        </Form.Item>
        {attributeDefs.length > 0 && (
          <div className="mb-6">
            <div className="mb-2 text-sm text-[#1D1E1F]">属性</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 p-5 bg-[#F9F9F9] rounded-xl">
              {attributeDefs.map((field) => (
                <Form.Item key={field.key} label={field.label} name={['attributes', field.key]} className="!mb-2">
                  {field.options ? (
                    <Select allowClear options={field.options} placeholder={`请选择${field.label}`} />
                  ) : (
                    <Input maxLength={50} showCount placeholder={`请输入${field.label}`} />
                  )}
                </Form.Item>
              ))}
            </div>
          </div>
        )}
        <Form.Item label="内容" name="summary" >
          <Input.TextArea rows={5} maxLength={500} showCount style={{ resize: 'none' }} placeholder="记录对该实体的整体认知与总结" />
        </Form.Item>
        <section>
          <div className="mb-4 flex items-center justify-between">
            <h3 className="text-sm font-medium text-[#1D1E1F]">相关</h3>
          </div>
          <div className="space-y-2">
            {(currentEntity?.associated_memories ?? [])
              .filter((item) => !removedAssociationIds.includes(item.id))
              .map((item) => (
                <div key={String(item.id)} className="flex items-center justify-between rounded-lg border p-3">
                  <div>
                    <span className="text-sm font-medium">{item.title}</span>
                    <div className="text-xs text-gray-500">{item.type_label}</div>
                    {item.relation_labels?.length ? (
                      <div className="mt-1 text-xs text-gray-500">{item.relation_labels.join(' · ')}</div>
                    ) : null}
                    {item.source_file ? (
                      <div className="mt-1 text-xs text-gray-500">来源：{formatSourceFile(item.source_file)}</div>
                    ) : null}
                  </div>
                  {item.editable === false ? (
                    <span className="text-xs text-gray-500">AI提取 · 只读</span>
                  ) : (
                    <Button type="text" size="small" title="仅解除手动关联，不影响自动会议关系" onClick={() => handleRemoveAssociation(item.id)}>移除</Button>
                  )}
                </div>
              ))}
            {stagedPickedEntities.map((item) => (
              <div key={String(item.id)} className="flex items-center justify-between rounded-lg border p-3">
                <div><span className="text-sm font-medium">{item.canonical_name}</span><div className="text-xs text-gray-500">{factEntityTypeLabel(item.entity_type, schema)}</div></div>
                <Button type="text" size="small" onClick={() => setStagedPickedEntities((prev) => prev.filter((p) => p.id !== item.id))}>移除</Button>
              </div>
            ))}
          </div>
          <div
            className="mt-3 cursor-pointer h-20 bg-[#fafbfc] text-primary rounded-xl flex-center gap-1 border border-dashed hover:bg-slate-100"
            onClick={() => setRelationModalOpen(true)}
          >
            <PlusOutlined />
            添加关联
          </div>
        </section>
      </Form>
      <RelationPickerModal
        open={relationModalOpen}
        onClose={() => setRelationModalOpen(false)}
        onConfirm={handlePickRelations}
        schema={schema}
        excludeEntityId={currentEntity?.id}
        excludeFactsIds={Array.from(
          new Set([
            // 仅排除仍保留的关联；用户先移除后可以在同一抽屉中重新选回。
            ...(currentEntity?.associated_memories ?? [])
              .filter((item) => !removedAssociationIds.includes(item.id))
              .map((item) => item.id),
            ...stagedPickedEntities.map((p) => p.id),
          ]),
        )}
      />
    </Drawer>
  )
}
