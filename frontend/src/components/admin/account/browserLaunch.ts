export interface LaunchSettings {
  browser: 'chrome' | 'edge' | 'chromium'
  user_agent: string
  locale: string
  timezone: string
  proxy: string
}

export function validLaunch(profile: string, s: LaunchSettings): boolean {
  if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(profile) || !['chrome', 'edge', 'chromium'].includes(s.browser)) return false
  if (new TextEncoder().encode(s.user_agent).length > 512 || /[^ -~]/.test(s.user_agent)) return false
  if (s.locale && !/^[a-zA-Z]{2,3}([_-][a-zA-Z0-9]{2,8})*$/.test(s.locale)) return false
  if (s.proxy && (s.proxy.length > 280 || !/^(http|socks5):\/\/[a-zA-Z0-9][a-zA-Z0-9.-]*:[1-9][0-9]{0,4}$/.test(s.proxy) || Number(s.proxy.split(':')[2]) > 65535)) return false
  if (s.timezone) {
    try {
      new Intl.DateTimeFormat('en', { timeZone: s.timezone })
    } catch { return false }
  }
  return true
}

export function launchCommand(origin: string, profile: string, s: LaunchSettings, pair: boolean): string {
  if (!validLaunch(profile, s)) return ''
  const quote = (v: string) => "'" + v.replaceAll("'", "'\\''") + "'"
  const args = ['./chatgpt-browser-agent', '--gateway-url', quote(origin), '--browser', s.browser, '--profile', profile]
  for (const [flag, value] of [['user-agent', s.user_agent], ['locale', s.locale], ['timezone', s.timezone], ['browser-proxy', s.proxy]]) {
    if (value) args.push('--' + flag, quote(value))
  }
  if (pair) args.push('--pairing-code-prompt')
  return args.join(' ')
}
