import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import OpenAIDeviceRegistrationField from './OpenAIDeviceRegistrationField.vue'
import {
  REGISTERED_DEVICE_KEY, INSTALLATION_ID_KEY, MANUAL_UA_KEY, buildRegisteredUserAgent, defaultRegisteredDeviceSettings,
  readRegisteredDeviceSettings, writeRegisteredDeviceSettings, applyCreateRegisteredDeviceSettings,
  readRegisteredInstallationID, validRegisteredInstallationID, writeRegisteredInstallationID
} from './openaiDeviceSettings'

const manual = {
  ...defaultRegisteredDeviceSettings(),
  mode: 'manual' as const,
  name: 'My workstation',
  os: 'Linux',
  osVersion: '6.8',
  architecture: 'x86_64',
  client: 'codex_cli_rs',
  clientVersionMode: 'pinned' as const,
  clientVersion: '0.144.0',
  terminal: '',
}

describe('local device registration', () => {
  it('defaults to auto and rejects malformed values', () => {
    for (const value of [undefined, null, [], 'manual', { mode: 'invalid' }]) {
      expect(readRegisteredDeviceSettings({ [REGISTERED_DEVICE_KEY]: value })).toEqual(defaultRegisteredDeviceSettings())
    }
  })

  it('round trips registration without touching TLS, device ID or session ID', () => {
    const extra = { [INSTALLATION_ID_KEY]: 'existing-id', openai_session_id: 'existing-session', enable_tls_fingerprint: true }
    writeRegisteredDeviceSettings(extra, manual)
    expect(readRegisteredDeviceSettings(extra)).toEqual(manual)
    expect(extra).toMatchObject({ [INSTALLATION_ID_KEY]: 'existing-id', openai_session_id: 'existing-session', enable_tls_fingerprint: true })
  })

  it('normalizes malformed local metadata and treats old versioned profiles as pinned', () => {
    const value = readRegisteredDeviceSettings({ [REGISTERED_DEVICE_KEY]: { mode: 'manual', os: 'invalid', name: 'x\u0000y', clientVersion: 'a'.repeat(100), architecture: 1 } })
    expect(value.os).toBe('invalid')
    expect(value.name).toBe('xy')
    expect(value.clientVersion.length).toBe(64)
    expect(value.clientVersionMode).toBe('pinned')
    expect(value.architecture).toBe('')
  })

  it('clears registration explicitly in auto mode without clearing the existing installation ID', () => {
    const extra: Record<string, unknown> = { [REGISTERED_DEVICE_KEY]: manual, [INSTALLATION_ID_KEY]: 'existing-id' }
    writeRegisteredDeviceSettings(extra, defaultRegisteredDeviceSettings())
    expect(extra[REGISTERED_DEVICE_KEY]).toEqual({ mode: 'auto' })
    expect(extra[MANUAL_UA_KEY]).toBe('')
    expect(extra[INSTALLATION_ID_KEY]).toBe('existing-id')
  })

  it('omits unselected registration on import and does not modify other metadata', () => {
    const extra = { [REGISTERED_DEVICE_KEY]: manual, [INSTALLATION_ID_KEY]: 'existing-id' }
    applyCreateRegisteredDeviceSettings(extra, manual, false)
    expect(extra).toEqual({ [INSTALLATION_ID_KEY]: 'existing-id' })
    applyCreateRegisteredDeviceSettings(extra, manual, true)
    expect(readRegisteredDeviceSettings(extra)).toEqual(manual)
  })

  it('builds and persists a pinned legacy client identity', () => {
    const extra: Record<string, unknown> = {}
    writeRegisteredDeviceSettings(extra, manual)
    expect(extra[MANUAL_UA_KEY]).toBe('codex_cli_rs/0.144.0 (Linux 6.8; x86_64)')
    expect(buildRegisteredUserAgent({ ...manual, os: 'Windows', architecture: 'arm64' })).toContain('(Windows 6.8; arm64)')
    expect(() => writeRegisteredDeviceSettings(extra, { ...manual, clientVersion: 'bad' })).toThrow()
    expect(extra[MANUAL_UA_KEY]).toBe('codex_cli_rs/0.144.0 (Linux 6.8; x86_64)')
  })

  it('uses a server-managed version for new profiles and does not persist a stale User-Agent', () => {
    const latest = { ...defaultRegisteredDeviceSettings(), mode: 'manual' as const }
    const extra: Record<string, unknown> = {}
    expect(buildRegisteredUserAgent(latest)).toBe('codex_cli_rs/{server-managed} (Ubuntu 22.4.0; x86_64) xterm-256color')
    writeRegisteredDeviceSettings(extra, latest)
    expect(readRegisteredDeviceSettings(extra)).toEqual(latest)
    expect(extra[MANUAL_UA_KEY]).toBe('')
    expect(extra[REGISTERED_DEVICE_KEY]).toMatchObject({ clientVersionMode: 'latest', client: 'codex_cli_rs' })
  })

  it('rejects unsupported values in server-managed mode before mutating settings', () => {
    const extra: Record<string, unknown> = { existing: true }
    const latest = { ...defaultRegisteredDeviceSettings(), mode: 'manual' as const, os: 'Windows', osVersion: '11' }
    expect(() => writeRegisteredDeviceSettings(extra, latest)).toThrow('Choose a supported operating system profile')
    expect(extra).toEqual({ existing: true })
  })
})

describe('explicit single-account installation registration', () => {
  it('never changes an untouched ID or generates a new ID', () => {
    const extra = { [INSTALLATION_ID_KEY]: 'original' }
    writeRegisteredInstallationID(extra, 'new-id', false)
    expect(extra[INSTALLATION_ID_KEY]).toBe('original')
    expect(readRegisteredInstallationID({})).toBe('')
  })

  it('accepts a supplied identifier and explicitly clears it when blank', () => {
    const extra = { openai_session_id: 'unchanged' } as Record<string, unknown>
    writeRegisteredInstallationID(extra, '  installation-123  ', true)
    expect(readRegisteredInstallationID(extra)).toBe('installation-123')
    writeRegisteredInstallationID(extra, '', true)
    expect(readRegisteredInstallationID(extra)).toBe('')
    expect(extra.openai_session_id).toBe('unchanged')
  })

  it('rejects header control characters without mutation', () => {
    const extra = { [INSTALLATION_ID_KEY]: 'original' }
    for (const value of ['bad\nvalue', 'bad\u0000id']) {
      expect(validRegisteredInstallationID(value)).toBe(false)
      expect(() => writeRegisteredInstallationID(extra, value, true)).toThrow()
      expect(extra[INSTALLATION_ID_KEY]).toBe('original')
    }
  })
})

describe('registration field', () => {
  it('starts in auto, shows select controls in manual mode and emits separate copies', async () => {
    const original = defaultRegisteredDeviceSettings()
    const wrapper = mount(OpenAIDeviceRegistrationField, { props: { modelValue: original } })
    expect(wrapper.find('[data-testid="device-name"]').exists()).toBe(false)
    await wrapper.get('[data-testid="device-registration-mode"]').setValue('manual')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([{ ...original, mode: 'manual' }])
    await wrapper.setProps({ modelValue: { ...original, mode: 'manual' } })
    for (const id of ['device-client-type', 'device-os-profile', 'device-architecture', 'device-version-mode', 'device-terminal']) {
      expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(true)
    }
    await wrapper.get('[data-testid="device-name"]').setValue('Second workstation')
    expect(wrapper.emitted('update:modelValue')?.[1]).toEqual([{ ...original, mode: 'manual', name: 'Second workstation' }])
    expect(original.name).toBe('')
    wrapper.unmount()
  })
})
