// 时间工具

export type { AgentModel, AgentModelOption } from './agent-model.js'
// 智能体模型
export { buildAgentModelOptions } from './agent-model.js'
// 异步工具
export {
  type IdleCallbackOptions,
  loadScript,
  removeScript,
  runOnIdle,
  sleep
} from './async.js'
// Base64
export {
  base64Decode,
  base64DecodeBytes,
  base64Encode,
  base64EncodeBytes,
  base64ToBlob,
  base64ToFile,
  base64URLDecode,
  base64URLEncode,
  blobToBase64,
  fileToBase64,
  isValidBase64,
  isValidBase64URL
} from './base64.js'
// 缓存管理
export { CacheManager, CacheMode, cacheManager } from './cache.js'
// Chunk 加载错误处理
export {
  forceReload,
  handleChunkLoadError,
  isChunkLoadError,
  onChunkLoadError,
  setupChunkErrorHandler
} from './chunk-error.js'
// 复制工具
export { copyImageToClip, copyToClip } from './copy.js'
// 多语言 CSV 解析（source.csv → vue-i18n messages）
export { csvToMessages, parseCSV } from './csv-to-messages.js'
// 日期范围
export { type DateRangeResult, getRangeStartEndDates } from './date-range.js'
// 防抖
export { debounce } from './debounce.js'
// 默认图片处理
export {
  attachDefaultImg,
  detachDefaultImg
} from './default-img.js'
// 事件总线
export { eventBus } from './event-bus.js'
// 错误采集上报
export {
  type ErrorApiInfo,
  type ErrorApiInput,
  type ErrorApp,
  type ErrorEventPayload,
  type ErrorKind,
  type ErrorLevel,
  type ErrorOperator,
  type ErrorReportInput,
  type ErrorReporterOptions,
  type ErrorSampling,
  flushErrorReporter,
  initErrorReporter,
  reportApiError,
  reportError,
  reportReactError,
  resetErrorReporterForTest
} from './error-reporter.js'
// 文件工具
export {
  downloadFile,
  downloadImage,
  downloadSvgAsImage,
  type FormatFileInfoResult,
  formatFileInfo,
  formatFileSize,
  getFileIconPath,
  getOfficeFileType,
  isKKFileViewSupported,
  isOfficeFile
} from './file.js'
// 表单验证规则
export {
  accountValidator,
  emailValidator,
  generateInputRules,
  imageValidator,
  linkValidator,
  mobileOrEmailValidator,
  mobileValidator,
  numberValidator,
  passwordValidator,
  pathValidator,
  portValidator,
  type RuleItem,
  textValidator,
  urlValidator,
  type ValidatorOpts,
  variableValidator
} from './form-rule.js'
// ID 工具
export { generateRandomId, generateUUID } from './id.js'
// 图标转 File
export {
  type CreateIconFileConfig,
  createIconFileFromStatic,
  type IconConfig,
  iconConfig
} from './img-to-file.js'
// 输入工具
export {
  type KeydownLike,
  noSpaceKeydownHandler,
  numberInputKeydownHandler,
  removeNumberInputRestrict,
  restrictToNumberInput
} from './input.js'
// 类型守卫
export * from './is.js'
// 通用 JSON token 编解码（base64url + JSON.stringify）
export {
  appendJsonTokenToUrl,
  decodeJsonToken,
  encodeJsonToken
} from './json-token.js'
// 统一日志出口（noConsole 设为 error 后，业务代码只能走这里）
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
// 多账号冲突检测核心
export {
  type AccountIdentity,
  type OnAccountConflict,
  type OnTokenRemoved,
  watchAccountConflict
} from './multi-account.js'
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
// 密码强度策略（weak / medium / strong 门槛的唯一权威定义）
export {
  countPasswordClasses,
  isPasswordStrength,
  PASSWORD_STRENGTH_RULES,
  PASSWORD_STRENGTHS,
  type PasswordFailure,
  type PasswordStrength,
  type PasswordStrengthRule,
  passwordHasChinese,
  passwordHasSpace,
  validatePasswordByStrength
} from './password.js'
export { buildPresetIconUrl, type PresetIconUrlOptions } from './preset-icon-url.js'
// 滚动工具
export {
  findScrollContainer,
  scrollToElement,
  scrollToElementAsync
} from './scroll.js'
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
export { JSONParse, safeParseJson } from './string.js'
// 问候/时间段（与 moment 互补）
export { getGreetingByTime } from './time.js'
// 唯一名称生成
export { generateUniqueFileName, generateUniqueFolderName } from './unique-name.js'
// URL 工具
export { isInternalNetwork, isUrl, joinUrl, resolveAssetUrl } from './url.js'
