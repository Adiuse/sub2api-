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

const supportedOSProfiles = new Set(['Ubuntu|22.4.0', 'Linux|6.8', 'Mac OS X|14.0'])
const supportedArchitectures = new Set(['x86_64', 'arm64'])
const supportedTerminals = new Set(['', 'xterm-256color', 'iTerm', 'screen'])

function text(value: unknown, max: number): string {
  return typeof value === 'string' ? value.replace(/[\u0000-\u001f\u007f]/g, '').trim().slice(0, max) : ''
}

export function buildRegisteredUserAgent(value: RegisteredDeviceSettings): string {
  if (value.mode !== 'manual') return ''

  const { client, clientVersion, os, osVersion, architecture, terminal } = value
  if ([client, clientVersion, os, osVersion, architecture, terminal].some(v => /[^\x20-\x7e]/.test(v))) {
    throw new Error('User-Agent fields must use printable ASCII')
  }

  const product = client.trim()
  if (!product || /[\/()]/.test(product)) throw new Error('Choose a supported client type')

  const normalizedOS = os.trim()
  const normalizedOSVersion = osVersion.trim()
  const normalizedArchitecture = architecture.trim()
  const normalizedTerminal = terminal.trim()
  if (!normalizedOS || !normalizedOSVersion || !normalizedArchitecture || /[();]/.test(normalizedOS + normalizedOSVersion + normalizedArchitecture)) {
    throw new Error('Choose an operating system and architecture')
  }

  if (value.clientVersionMode === 'latest') {
    if (product !== 'codex_cli_rs') throw new Error('Latest supported version is currently available for Codex CLI only')
    if (!supportedOSProfiles.has(`${normalizedOS}|${normalizedOSVersion}`)) throw new Error('Choose a supported operating system profile')
    if (!supportedArchitectures.has(normalizedArchitecture)) throw new Error('Choose a supported architecture')
    if (!supportedTerminals.has(normalizedTerminal)) throw new Error('Choose a supported terminal')
    return `${product}/{server-managed} (${normalizedOS} ${normalizedOSVersion}; ${normalizedArchitecture})${normalizedTerminal ? ' ' + normalizedTerminal : ''}`
  }

  const version = clientVersion.trim()
  if (version.length > 64 || !/^[0-9]+(\.[0-9]+){1,3}(-[0-9A-Za-z.]+)?$/.test(version)) {
    throw new Error('The saved client version is invalid')
  }
  return `${product}/${version} (${[normalizedOS, normalizedOSVersion].filter(Boolean).join(' ')}; ${normalizedArchitecture})${normalizedTerminal ? ' ' + normalizedTerminal : ''}`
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
    os: text(raw.os, Number.MAX_SAFE_INTEGER),
    osVersion: text(raw.osVersion, Number.MAX_SAFE_INTEGER),
    architecture: text(raw.architecture, Number.MAX_SAFE_INTEGER),
    client: text(raw.client, Number.MAX_SAFE_INTEGER) || 'codex_cli_rs',
    clientVersionMode,
    clientVersion,
    terminal: text(raw.terminal, Number.MAX_SAFE_INTEGER),
  }
}

export function writeRegisteredDeviceSettings(extra: Record<string, unknown>, value: RegisteredDeviceSettings): void {
  // Validate and render the preview before mutating the account payload.
  buildRegisteredUserAgent(value)
  const clean = readRegisteredDeviceSettings({ [REGISTERED_DEVICE_KEY]: value })
  // Explicit auto restores the existing credential/global behavior.
  extra[REGISTERED_DEVICE_KEY] = clean.mode === 'manual' ? clean : { mode: 'auto' }
  // Latest mode is resolved by the backend on every request; never persist a stale versioned UA.
  extra[MANUAL_UA_KEY] = clean.mode === 'manual' && clean.clientVersionMode === 'pinned'
    ? buildRegisteredUserAgent(clean)
    : ''
}

export function applyCreateRegisteredDeviceSettings(extra: Record<string, unknown>, value: RegisteredDeviceSettings, apply: boolean): void {
  // Omission leaves an existing imported account's local metadata unchanged.
  if (apply) writeRegisteredDeviceSettings(extra, value)
  else {
    delete extra[REGISTERED_DEVICE_KEY]
    delete extra[MANUAL_UA_KEY]
  }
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
