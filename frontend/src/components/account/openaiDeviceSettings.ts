// Device metadata is self-reported; the backend validates the selected profile before use.
export const MANUAL_UA_KEY = 'openai_manual_client_ua'
export const REGISTERED_DEVICE_KEY = 'local_registered_device_v1'
export const INSTALLATION_ID_KEY = 'openai_device_id'

export type RegisteredClientVersionMode = 'latest' | 'pinned'

export interface RegisteredDeviceSettings {
  mode: 'auto' | 'manual'
  name: string
  os: string
  osVersion: string
  architecture: string
  client: string
  clientVersionMode: RegisteredClientVersionMode
  clientVersion: string
  terminal: string
}

function stripHeaderControls(value: string): string {
  let result = ''
  for (const character of value) {
    const code = character.codePointAt(0) ?? 0
    if (code >= 0x20 && code !== 0x7f) result += character
  }
  return result
}

function text(value: unknown, max: number): string {
  return typeof value === 'string' ? stripHeaderControls(value).trim().slice(0, max) : ''
}

export const defaultRegisteredDeviceSettings = (): RegisteredDeviceSettings => ({
  mode: 'auto',
  name: '',
  os: 'Ubuntu',
  osVersion: '22.4.0',
  architecture: 'x86_64',
  client: 'codex_cli_rs',
  clientVersionMode: 'latest',
  clientVersion: '',
  terminal: 'xterm-256color',
})

function validateProfileFields(value: RegisteredDeviceSettings): void {
  const { client, os, osVersion, architecture, terminal } = value
  if ([client, os, osVersion, architecture, terminal].some(v => /[^\x20-\x7e]/.test(v))) {
    throw new Error('Device profile fields must use printable ASCII')
  }

  const product = client.trim()
  if (!product || /[\/()]/.test(product)) throw new Error('Choose a supported client type')
  if (value.clientVersionMode === 'latest' && product !== 'codex_cli_rs') {
    throw new Error('Latest supported version is currently available for Codex CLI only')
  }

  const normalizedOS = os.trim()
  const normalizedOSVersion = osVersion.trim()
  const normalizedArchitecture = architecture.trim()
  const normalizedTerminal = terminal.trim()
  if (!normalizedOS || !normalizedOSVersion || !normalizedArchitecture ||
      /[();]/.test(normalizedOS + normalizedOSVersion + normalizedArchitecture + normalizedTerminal)) {
    throw new Error('Choose a supported operating system and architecture')
  }
}

export function buildRegisteredUserAgent(value: RegisteredDeviceSettings, effectiveVersion = ''): string {
  if (value.mode !== 'manual') return ''
  validateProfileFields(value)

  const version = (value.clientVersionMode === 'pinned' ? value.clientVersion : effectiveVersion).trim()
  if (version.length > 64 || !/^[0-9]+(\.[0-9]+){1,3}(-[0-9A-Za-z.]+)?$/.test(version)) {
    throw new Error('The current supported Codex client version is unavailable or invalid')
  }

  const os = [value.os.trim(), value.osVersion.trim()].filter(Boolean).join(' ')
  return `${value.client.trim()}/${version} (${os}; ${value.architecture.trim()})${value.terminal.trim() ? ' ' + value.terminal.trim() : ''}`
}

export function readRegisteredDeviceSettings(extra?: Record<string, unknown> | null): RegisteredDeviceSettings {
  const value = extra?.[REGISTERED_DEVICE_KEY]
  if (!value || typeof value !== 'object' || Array.isArray(value)) return defaultRegisteredDeviceSettings()

  const raw = value as Record<string, unknown>
  if (raw.mode !== 'manual') return defaultRegisteredDeviceSettings()

  const clientVersion = text(raw.clientVersion, 64)
  const clientVersionMode: RegisteredClientVersionMode =
    raw.clientVersionMode === 'latest' ? 'latest' : ((raw.clientVersionMode === 'pinned' && clientVersion) || clientVersion ? 'pinned' : 'latest')

  return {
    mode: 'manual',
    name: text(raw.name, 100),
    os: text(raw.os, 100),
    osVersion: text(raw.osVersion, 32),
    architecture: text(raw.architecture, 32),
    client: text(raw.client, 64) || 'codex_cli_rs',
    clientVersionMode,
    clientVersion,
    terminal: text(raw.terminal, 64),
  }
}

export function writeRegisteredDeviceSettings(extra: Record<string, unknown>, value: RegisteredDeviceSettings): void {
  const clean = readRegisteredDeviceSettings({ [REGISTERED_DEVICE_KEY]: value })
  validateProfileFields(clean)
  if (clean.clientVersionMode === 'latest') clean.clientVersion = ''
  // Build and validate a legacy pinned UA before mutating either stored key.
  const manualUA = clean.mode === 'manual' && clean.clientVersionMode === 'pinned'
    ? buildRegisteredUserAgent(clean)
    : ''
  // Explicit auto restores the existing credential/global behavior.
  extra[REGISTERED_DEVICE_KEY] = clean.mode === 'manual' ? clean : { mode: 'auto' }
  // Latest mode is resolved by the backend on every request; never persist a stale versioned UA.
  extra[MANUAL_UA_KEY] = manualUA
}

export function applyCreateRegisteredDeviceSettings(extra: Record<string, unknown>, value: RegisteredDeviceSettings, apply: boolean): void {
  // An unchecked import option must preserve any metadata already present on the imported account.
  if (!apply) return
  writeRegisteredDeviceSettings(extra, value)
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
