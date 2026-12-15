export type NativeBrowser = 'chrome' | 'chromium' | 'edge'

export interface BrowserSelection {
  mode: 'current' | 'dedicated'
  browser: NativeBrowser
  profile: string
}

const key = 'sub2api.chatgpt.local-browser-preference.v1'
const chatgptURL = 'https://chatgpt.com/'
const browsers = new Set<string>(['chrome', 'chromium', 'edge'])

export function defaultBrowserSelection(): BrowserSelection {
  return { mode: 'current', browser: 'chrome', profile: 'default' }
}

export function isValidBrowserSelection(value: unknown): value is BrowserSelection {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false
  const v = value as Record<string, unknown>
  return (v.mode === 'current' || v.mode === 'dedicated') &&
    typeof v.browser === 'string' && browsers.has(v.browser) &&
    typeof v.profile === 'string' && /^[a-z0-9][a-z0-9_-]{0,31}$/.test(v.profile)
}

export function readBrowserSelection(): BrowserSelection {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(key) ?? 'null')
    return isValidBrowserSelection(value) ? value : defaultBrowserSelection()
  } catch {
    return defaultBrowserSelection()
  }
}

export function saveBrowserSelection(value: BrowserSelection): void {
  if (!isValidBrowserSelection(value)) return
  try {
    // The launcher preference is local, contains no credentials, and is not an account binding.
    localStorage.setItem(key, JSON.stringify({
      mode: value.mode, browser: value.browser, profile: value.profile
    }))
  } catch {
    // Browser storage may be disabled; the current tab can still use its selection.
  }
}

export function browserLoginHref(value: BrowserSelection): string {
  if (!isValidBrowserSelection(value) || value.mode === 'current') return chatgptURL
  const params = new URLSearchParams({ browser: value.browser, profile: value.profile })
  return 'sub2api-chatgpt://open?' + params.toString()
}
