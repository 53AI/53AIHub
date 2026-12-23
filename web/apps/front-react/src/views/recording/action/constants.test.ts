import { beforeEach, describe, expect, it } from 'vitest'
import { sceneCategoryOf, sceneLabel, sourceTypeLabel, statusLabel } from './constants'

describe('行动页文案映射', () => {
  beforeEach(() => {
    localStorage.setItem('default_lang', 'zh-cn')
  })

  /**
   * 回归：场景下拉与「类型」列曾经直接渲染后端 wire 类型串
   * （deep_research / document_generation），界面上露出下划线 key。
   * 映射规则对齐 Flutter ActionCategory.fromWire。
   */
  it('场景 wire 类型归一为中文，不露下划线 key', () => {
    expect(sceneLabel('deep_research')).toBe('深度研究')
    expect(sceneLabel('document_generation')).toBe('方案制定')
    expect(sceneLabel('analysis')).toBe('分析测算')
    expect(sceneLabel('sop')).toBe('制度制作')
    expect(sceneLabel('custom')).toBe('日常行动')
  })

  it('旧数据 / 跨接口别名收敛到同一类别（与 Flutter 一致）', () => {
    expect(sceneCategoryOf('research')).toBe('deep_research')
    expect(sceneCategoryOf('document')).toBe('deep_research')
    expect(sceneCategoryOf('solution')).toBe('proposal')
    expect(sceneCategoryOf('calculation')).toBe('analysis')
    expect(sceneCategoryOf('policy')).toBe('policy')
    expect(sceneCategoryOf(null)).toBe('custom')
  })

  it('后端 type_label 有效时优先于本地映射', () => {
    expect(sceneLabel('analysis', '客户自定义场景')).toBe('客户自定义场景')
    // 含下划线的 label 说明后端没翻译过，退回本地映射
    expect(sceneLabel('analysis', 'analysis')).toBe('分析测算')
  })

  it('未识别的新类型原样展示，不冒充「日常行动」', () => {
    expect(sceneLabel('brand_new_type')).toBe('brand_new_type')
  })

  it('状态与来源类型同样走语言包', () => {
    expect(statusLabel('awaiting_review')).toBe('待验收')
    expect(statusLabel('executing')).toBe('执行中')
    expect(statusLabel('some_unknown_status')).toBe('some_unknown_status')
    expect(sourceTypeLabel('insight')).toBe('洞察')
    expect(sourceTypeLabel('meeting')).toBe('录音')
  })
})
