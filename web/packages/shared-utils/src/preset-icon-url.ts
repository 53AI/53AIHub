export type PresetIconUrlOptions = {
  radius?: number
}

/**
 * Build a stable URL for a system-provided icon composition.
 * The original icon and its colors remain data, not an uploaded image.
 */
export const buildPresetIconUrl = (
  localIconPath: string,
  backgroundColor: string,
  iconColor: string,
  options?: PresetIconUrlOptions
): string => {
  const iconUrl = new URL(localIconPath)
  const match = iconUrl.pathname.match(
    /^(.*)\/api\/images\/icon\/icon(\d+)\.png$/i
  )
  const iconId = Number(match?.[2])
  if (!match || !Number.isInteger(iconId) || iconId < 1) {
    throw new Error('Unsupported preset icon path')
  }

  const params = new URLSearchParams({
    icon: String(iconId),
    bg: backgroundColor,
    fg: iconColor
  })
  if (options?.radius !== undefined) {
    params.set('radius', String(options.radius))
  }

  const endpointPath = `${match[1]}/api/preset-icon`
  return `${iconUrl.origin}${endpointPath}?${params.toString()}`
}
