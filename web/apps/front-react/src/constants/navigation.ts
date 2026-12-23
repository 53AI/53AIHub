export const NAVIGATION_TYPE = {
  SYSTEM: 1,
  EXTERNAL: 2,
  CUSTOM: 3,
} as const
export type NavigationType = (typeof NAVIGATION_TYPE)[keyof typeof NAVIGATION_TYPE]

export const NAVIGATION_TARGET = {
  SELF: 1,
  BLANK: 2,
} as const
export type NavigationTarget = (typeof NAVIGATION_TARGET)[keyof typeof NAVIGATION_TARGET]

/** 是否包含 KM 功能，与 .env 中 VITE_INCLUDE_KM 一致 */
export const includeKm = import.meta.env.VITE_INCLUDE_KM === 'true'
