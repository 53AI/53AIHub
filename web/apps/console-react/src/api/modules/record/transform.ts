import {
    type RecordItem,
    type RecordDisplayItem,
    THINKING_MODE,
    RESPONSE_STATUS,
    KNOWLEDGE_TYPE,
    SOURCE_TYPE,
} from './types'
import { getSimpleDateFormatString } from '@km/shared-utils'
import { t } from '@/locales'

type RecordAsker = Pick<RecordItem, 'user_id' | 'visitor_id' | 'source' | 'request_source'>

/**
 * 解析提问人展示文案。
 * 内部用户优先展示昵称；API 接入没有内部账号，回退到 visitor_id 并标注为 API 用户。
 */
export const resolveRecordAskerName = (
  item: RecordAsker,
  userMap: Record<number, string> = {},
): string => {
  const nickname = item.user_id !== undefined ? userMap[item.user_id] : undefined
  if (nickname) return nickname

  const requestSource = item.request_source || item.source
  const isApiSource =
    typeof requestSource === 'string' && requestSource.toLowerCase() === SOURCE_TYPE.API

  const visitorId = item.visitor_id != null ? String(item.visitor_id).trim() : ''
  if (visitorId && (isApiSource || visitorId.startsWith('api_'))) {
    return t('search-record.api_user', { visitor: visitorId })
  }

  return isApiSource ? t('search-record.api_user_unknown') : ''
}

export const ThinkingModeContent = {
  [THINKING_MODE.QUICK_ANSWER]: window.$t('search-record.quick_answer'),
  [THINKING_MODE.DEEP_THINKING]: window.$t('search-record.deep_think'),
}

export const ResponseStatusContent = {
  [RESPONSE_STATUS.NORMAL]: window.$t('search-record.normal'),
  [RESPONSE_STATUS.REFUSED]: window.$t('search-record.refused'),
}

export const KnowledgeTypeContent = {
  [KNOWLEDGE_TYPE.KNOWLEDGE_BASE]: window.$t('search-record.knowledge_doc'),
  [KNOWLEDGE_TYPE.WEB]: window.$t('search-record.online_search'),
  [KNOWLEDGE_TYPE.SPECIFIED_KNOWLEDGE_BASE]: window.$t('search-record.specified_content'),
  [KNOWLEDGE_TYPE.SPECIFIED_CONTENT]: window.$t('search-record.specified_content'),
  [KNOWLEDGE_TYPE.DOC_PLUS_DYNAMIC]: window.$t('search-record.doc_plus_dynamic'),
  [KNOWLEDGE_TYPE.DYNAMIC_KNOWLEDGE]: window.$t('module.dynamic_knowledge'),
  [KNOWLEDGE_TYPE.SPECIFIED_WIKI]: window.$t('search-record.specified_content'),
  [KNOWLEDGE_TYPE.DOC_PLUS_GRAPH]: window.$t('search-record.doc_plus_graph'),
  [KNOWLEDGE_TYPE.DOC_PLUS_DYNAMIC_PLUS_GRAPH]: window.$t('search-record.doc_plus_dynamic_plus_graph'),
}

export const transformRecordItem = (item: RecordItem): RecordDisplayItem => {
  const infos =
    (typeof item.parsed_message === 'object' && Array.isArray(item.parsed_message) &&
      item.parsed_message.filter(it => it.role === 'info')) ||
    []

  let knowledge_type_value = (KnowledgeTypeContent as any)[item.knowledge_type]
  let specified_content = ''

  infos.forEach((info: any) => {
    // info.content 不保证是合法 JSON（会话游标接口返回的历史消息同样走这里），解析失败直接跳过
    try {
      const infoContent = JSON.parse(info.content)
      if (infoContent?.type === 'specified_content') {
        specified_content = infoContent.content
      }
    } catch {
      // ignore malformed info content
    }
  })

  let original_question = item.original_question
  // 处理 original_question 可能是 JSON 数组的情况
  try {
    const parsed = JSON.parse(original_question)
    if (Array.isArray(parsed)) {
      const textItem = parsed.find((p: any) => p.type === 'text')
      if (textItem) {
        original_question = textItem.content
      }
    }
  } catch (_e) {
    original_question = original_question || item.message
  }

  return {
    ...item,
    thinking_mode_value: (ThinkingModeContent as any)[item.thinking_mode],
    response_status_value: (ResponseStatusContent as any)[item.response_status],
    knowledge_type_value,
    specified_content,
    updated_time: getSimpleDateFormatString({
      date: item.updated_time,
      format: 'YYYY-MM-DD hh:mm',
    }),
    nickname: '',
    original_question,
  }
}

export const transformRecordList = (items: RecordItem[]): RecordDisplayItem[] => {
  return items.map(transformRecordItem)
}

