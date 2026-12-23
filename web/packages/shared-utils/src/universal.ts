/**
 * Universal entry for environments without DOM (e.g. React Native).
 * Only re-exports modules that do not depend on document/window/navigator.
 * Use this from mobile app: import { ... } from '@km/shared-utils/universal'
 */

// 异步工具（仅 sleep，不含 loadScript/removeScript/runOnIdle）
export { sleep } from './async.js'
// Base64（仅字符串/字节，不导出 blob/file 相关）
export {
  base64Decode,
  base64DecodeBytes,
  base64Encode,
  base64EncodeBytes,
  base64URLDecode,
  base64URLEncode,
  isValidBase64,
  isValidBase64URL
} from './base64.js'
// 多语言 CSV 解析
export { csvToMessages, parseCSV } from './csv-to-messages.js'
// 日期范围
export { type DateRangeResult, getRangeStartEndDates } from './date-range.js'
// 防抖
export { debounce } from './debounce.js'

// 事件总线
export { eventBus } from './event-bus.js'
// 文件工具（仅纯逻辑，不导出 downloadFile 等 DOM 相关）
export { formatFileSize } from './file.js'
// ID 工具
export { generateRandomId, generateUUID } from './id.js'
// 类型守卫
export * from './is.js'
// 通用 JSON token 编解码（纯字符串，无 DOM 依赖）
export {
  appendJsonTokenToUrl,
  decodeJsonToken,
  encodeJsonToken
} from './json-token.js'
// 统一日志出口（无 DOM 依赖）
export {
  getLogLevel,
  type Logger,
  type LogLevel,
  type LogSink,
  logger,
  setLogLevel,
  setLogSink
} from './logger.js'
// MD5
export { md5 } from './md5.js'
// 时间工具
export {
  countDown,
  getCurrentDate,
  getCurrentMonth,
  getCurrentQuarter,
  getCurrentYear,
  getDatesInRange,
  getDateTimestamp,
  getFormatTimeStamp,
  getLastTimeAsDay,
  getLastTimeAsMonth,
  getLastTimeAsWeek,
  getSimpleDateFormatString,
  getTimeStamp,
  ONE_DAY_TIMESTAMP,
  ONE_HOUR_TIMESTAMP,
  ONE_MINUTE_TIMESTAMP,
  ONE_SECOND_TIMESTAMP,
  ONE_WEEK_TIMESTAMP
} from './moment.js'
// 对象工具
export {
  assign,
  compare,
  deepCopy,
  isEmptyObject,
  isValidKeyInObject,
  serialize,
  typeOfData
} from './object.js'
// 短ID
export {
  decodeShortId,
  decodeShortIdSync,
  encodeShortId,
  encodeShortIdSync,
  getEncodedLength,
  isValidShortId,
  isValidShortIdSync,
  supportsCompression
} from './short-id.js'
// 字符串工具
export { JSONParse } from './string.js'
// 问候/时间段
export { getGreetingByTime } from './time.js'
// 唯一名称生成
export { generateUniqueFileName, generateUniqueFolderName } from './unique-name.js'
// URL 工具（仅纯逻辑，不导出 isInternalNetwork）
export { isUrl, joinUrl } from './url.js'
