// Device metadata is self-reported; the explicit manual UA is used by the outbound resolver.
export const MANUAL_UA_KEY = 'openai_manual_client_ua'
export const REGISTERED_DEVICE_KEY = 'local_registered_device_v1'
export const INSTALLATION_ID_KEY = 'openai_device_id'
export interface RegisteredDeviceSettings {
  mode: 'auto' | 'manual'
  name: string
  os: string
  osVersion: string
  architecture: string
  client: string
  clientVersion: string
  terminal: string
}
export const defaultRegisteredDeviceSettings = (): RegisteredDeviceSettings => ({
  mode: 'auto', name: '', os: '', osVersion: '', architecture: '', client: '', clientVersion: '', terminal: ''
})
function text(value: unknown, max: number): string {
  return typeof value === 'string' ? value.replace(/[\u0000-\u001f\u007f]/g, '').trim().slice(0, max) : ''
}
export function buildRegisteredUserAgent(value: RegisteredDeviceSettings): string {
  if (value.mode !== 'manual') return ''
  const { client, clientVersion, os, osVersion, architecture, terminal } = value
  if ([client, clientVersion, os, osVersion, architecture, terminal].some(v => /[^\x20-\x7e]/.test(v))) throw new Error('User-Agent fields must use printable ASCII')
  const product = client.trim()
  const version = clientVersion.trim()
  if (!product || /[\/()]/.test(product)) throw new Error('Enter the client name before the version separator')
  if (version.length > 64 || !/^[0-9]+(\.[0-9]+){1,3}(-[0-9A-Za-z.]+)?$/.test(version)) throw new Error('Enter a valid client version')
  if (!os.trim() || !architecture.trim() || /[();]/.test(os + osVersion + architecture)) throw new Error('Enter OS and architecture without header delimiters')
  return `${product}/${version} (${[os.trim(), osVersion.trim()].filter(Boolean).join(' ')}; ${architecture.trim()})${terminal.trim() ? ' ' + terminal.trim() : ''}`
}
export function readRegisteredDeviceSettings(extra?: Record<string, unknown> | null): RegisteredDeviceSettings {
  const value = extra?.[REGISTERED_DEVICE_KEY]
  if (!value || typeof value !== 'object' || Array.isArray(value)) return defaultRegisteredDeviceSettings()
  const raw = value as Record<string, unknown>
  if (raw.mode !== 'manual') return defaultRegisteredDeviceSettings()
  return { mode: 'manual', name: text(raw.name, 100), os: text(raw.os, Number.MAX_SAFE_INTEGER),
    osVersion: text(raw.osVersion, Number.MAX_SAFE_INTEGER), architecture: text(raw.architecture, Number.MAX_SAFE_INTEGER),
    client: text(raw.client, Number.MAX_SAFE_INTEGER), clientVersion: text(raw.clientVersion, 64), terminal: text(raw.terminal, Number.MAX_SAFE_INTEGER) }
}
export function writeRegisteredDeviceSettings(extra: Record<string, unknown>, value: RegisteredDeviceSettings): void {
  const ua = buildRegisteredUserAgent(value)
  const clean = readRegisteredDeviceSettings({ [REGISTERED_DEVICE_KEY]: value })
  // Explicit auto restores the existing credential/global behavior.
  extra[REGISTERED_DEVICE_KEY] = clean.mode === 'manual' ? clean : { mode: 'auto' }
  extra[MANUAL_UA_KEY] = ua
}
export function applyCreateRegisteredDeviceSettings(extra: Record<string, unknown>, value: RegisteredDeviceSettings, apply: boolean): void {
  // Omission leaves an existing imported account's local metadata unchanged.
  if (apply) writeRegisteredDeviceSettings(extra, value)
  else { delete extra[REGISTERED_DEVICE_KEY]; delete extra[MANUAL_UA_KEY] }
}
export function readRegisteredInstallationID(extra?: Record<string, unknown> | null): string {
  const id = extra?.[INSTALLATION_ID_KEY]
  return typeof id === 'string' ? id.trim() : ''
}
export function validRegisteredInstallationID(value: string): boolean {
  // A blank value explicitly clears the configured ID. Do not generate IDs here.
  return !/[^\x20-\x7e]/.test(value)
}
export function writeRegisteredInstallationID(extra: Record<string, unknown>, value: string, apply: boolean): void {
  if (!apply) return
  if (!validRegisteredInstallationID(value)) throw new Error('Invalid registered installation ID')
  // The existing backend getter treats an empty string as absent.
  extra[INSTALLATION_ID_KEY] = value.trim()
}
