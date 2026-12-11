export interface OpenAITLSSettings {
  enabled: boolean
  profileId: number
}
export const defaultOpenAITLSSettings = (): OpenAITLSSettings => ({ enabled: false, profileId: 0 })
export const supportsOpenAITLS = (platform: string, type: string) => platform === 'openai' && type === 'oauth'
function profileID(value: unknown): number {
  return typeof value === 'number' && Number.isSafeInteger(value) && (value === -1 || value > 0) ? value : 0
}
export function readOpenAITLSSettings(extra?: Record<string, unknown> | null): OpenAITLSSettings {
  const enabled = extra?.enable_tls_fingerprint === true
  return { enabled, profileId: enabled ? profileID(extra?.tls_fingerprint_profile_id) : 0 }
}
export function writeOpenAITLSSettings(extra: Record<string, unknown>, settings: OpenAITLSSettings): void {
  extra.enable_tls_fingerprint = settings.enabled === true
  extra.tls_fingerprint_profile_id = settings.enabled === true ? profileID(settings.profileId) : 0
}
// Do not send imported or inherited settings without a deliberate choice.
// On the existing-account import path, omission preserves the stored values.
export function applyCreateOpenAITLSSettings(extra: Record<string, unknown>, settings: OpenAITLSSettings, touched: boolean): void {
  if (touched) writeOpenAITLSSettings(extra, settings)
  else {
    delete extra.enable_tls_fingerprint
    delete extra.tls_fingerprint_profile_id
  }
}
export function calculateCacheStatistics(input: number, read: number, creation: number) {
  if ([input, read, creation].some(n => !Number.isSafeInteger(n) || n < 0)) return null
  const total = input + read + creation
  if (!Number.isSafeInteger(total)) return null
  return { uncachedInput: input, cacheRead: read, cacheCreation: creation, totalInput: total,
    hitRate: total === 0 ? null : read / total * 100 }
}
export function reportedClientOS(userAgent: unknown): string {
  if (typeof userAgent !== 'string') return 'Unknown'
  const ua = userAgent.toLowerCase()
  if (/iphone|ipad|ipod|\bios\b/.test(ua)) return 'iOS / iPadOS'
  if (ua.includes('android')) return 'Android'
  if (/windows|\bwin32\b/.test(ua)) return 'Windows'
  if (/macintosh|mac os|macos|darwin/.test(ua)) return 'macOS'
  if (ua.includes('freebsd')) return 'FreeBSD'
  if (/linux|ubuntu|debian|fedora/.test(ua)) return 'Linux'
  return 'Unknown'
}
export function sevenDayUTCWindow(now = new Date()) {
  const start = new Date(now.getTime())
  start.setUTCDate(start.getUTCDate() - 6)
  return { start_date: start.toISOString().slice(0, 10), end_date: now.toISOString().slice(0, 10), timezone: 'UTC' }
}
