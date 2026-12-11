import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import OpenAIDeviceRegistrationField from './OpenAIDeviceRegistrationField.vue'
import {
  REGISTERED_DEVICE_KEY, INSTALLATION_ID_KEY, MANUAL_UA_KEY, buildRegisteredUserAgent, defaultRegisteredDeviceSettings,
  readRegisteredDeviceSettings, writeRegisteredDeviceSettings, applyCreateRegisteredDeviceSettings,
  readRegisteredInstallationID, validRegisteredInstallationID, writeRegisteredInstallationID,
  type RegisteredDeviceSettings,
} from './openaiDeviceSettings'

vi.mock('@/api/admin', () => ({
  adminAPI: {
    settings: {
      getSettings: vi.fn().mockResolvedValue({
        openai_codex_effective_client_version: '0.200.1',
        openai_codex_minimum_client_version: '0.144.0',
        openai_codex_device_profiles: [
          { id: 'ubuntu-22-4-x86_64-xterm', os: 'Ubuntu', os_version: '22.4.0', architecture: 'x86_64', terminal: 'xterm-256color' },
          { id: 'windows-11-x86_64-windows-terminal', os: 'Windows', os_version: '11', architecture: 'x86_64', terminal: 'WindowsTerminal' },
          { id: 'macos-14-arm64-iterm', os: 'Mac OS X', os_version: '14.0', architecture: 'arm64', terminal: 'iTerm' },
          { id: 'ubuntu-22-4-x86_64-screen', os: 'Ubuntu', os_version: '22.4.0', architecture: 'x86_64', terminal: 'screen' },
          { id: 'linux-6-8-x86_64-no-terminal', os: 'Linux', os_version: '6.8', architecture: 'x86_64', terminal: '' },
        ],
      }),
    },
  },
}))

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

  it('preserves imported device metadata when the apply checkbox is unchecked', () => {
    const extra = {
      [REGISTERED_DEVICE_KEY]: manual,
      [MANUAL_UA_KEY]: 'codex_cli_rs/0.144.0 (Linux 6.8; x86_64)',
      [INSTALLATION_ID_KEY]: 'existing-id',
    }
    const before = { ...extra }
    applyCreateRegisteredDeviceSettings(extra, defaultRegisteredDeviceSettings(), false)
    expect(extra).toEqual(before)
    applyCreateRegisteredDeviceSettings(extra, manual, true)
    expect(readRegisteredDeviceSettings(extra)).toEqual(manual)
  })

  it('builds and persists a pinned legacy client identity', () => {
    const extra: Record<string, unknown> = {}
    writeRegisteredDeviceSettings(extra, manual)
    expect(extra[MANUAL_UA_KEY]).toBe('codex_cli_rs/0.144.0 (Linux 6.8; x86_64)')
    expect(buildRegisteredUserAgent({ ...manual, os: 'Windows', osVersion: '11', architecture: 'x86_64', terminal: 'WindowsTerminal' })).toBe('codex_cli_rs/0.144.0 (Windows 11; x86_64) WindowsTerminal')
    expect(() => writeRegisteredDeviceSettings(extra, { ...manual, clientVersion: 'bad' })).toThrow()
    expect(extra[MANUAL_UA_KEY]).toBe('codex_cli_rs/0.144.0 (Linux 6.8; x86_64)')
  })

  it('renders the actual server-managed version instead of a placeholder', () => {
    const latest = { ...defaultRegisteredDeviceSettings(), mode: 'manual' as const }
    const extra: Record<string, unknown> = {}
    expect(buildRegisteredUserAgent(latest, '0.200.1')).toBe('codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color')
    writeRegisteredDeviceSettings(extra, latest)
    expect(readRegisteredDeviceSettings(extra)).toEqual(latest)
    expect(extra[MANUAL_UA_KEY]).toBe('')
    expect(extra[REGISTERED_DEVICE_KEY]).toMatchObject({ clientVersionMode: 'latest', client: 'codex_cli_rs' })
  })

  it('rejects invalid client versions before mutating settings', () => {
    const extra: Record<string, unknown> = { existing: true }
    expect(() => writeRegisteredDeviceSettings(extra, { ...manual, clientVersion: 'bad' })).toThrow()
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
  it('starts in auto, uses the backend catalogue and previews the real generated User-Agent', async () => {
    const original = defaultRegisteredDeviceSettings()
    const wrapper = mount(OpenAIDeviceRegistrationField, { props: { modelValue: original } })
    await flushPromises()
    expect(wrapper.find('[data-testid="device-name"]').exists()).toBe(false)
    await wrapper.get('[data-testid="device-registration-mode"]').setValue('manual')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([{ ...original, mode: 'manual' }])
    await wrapper.setProps({ modelValue: { ...original, mode: 'manual' } })
    expect(wrapper.get('[data-testid="generated-user-agent"]').text()).toContain(
      'codex_cli_rs/0.200.1 (Ubuntu 22.4.0; x86_64) xterm-256color',
    )

    await wrapper.get('[data-testid="device-os-profile"]').setValue('Windows|11')
    const windowsSettings = wrapper.emitted('update:modelValue')?.at(-1)?.[0] as RegisteredDeviceSettings
    expect(windowsSettings).toMatchObject({
      os: 'Windows',
      osVersion: '11',
      architecture: 'x86_64',
      terminal: 'WindowsTerminal',
    })
    await wrapper.setProps({ modelValue: windowsSettings })
    expect(wrapper.get('[data-testid="generated-user-agent"]').text()).toContain(
      'codex_cli_rs/0.200.1 (Windows 11; x86_64) WindowsTerminal',
    )

    await wrapper.get('[data-testid="device-name"]').setValue('Second workstation')
    const renamed = wrapper.emitted('update:modelValue')?.at(-1)?.[0] as RegisteredDeviceSettings
    expect(renamed).toMatchObject({ ...windowsSettings, name: 'Second workstation' })
    expect(original.name).toBe('')
    wrapper.unmount()
  })


  it('requires a verified device tuple before unrelated profile edits', async () => {
    const unsupported = {
      ...defaultRegisteredDeviceSettings(),
      mode: 'manual' as const,
      os: 'Mac OS X',
      osVersion: '15.1.0',
      architecture: 'arm64',
      terminal: 'iTerm.app',
    }
    const wrapper = mount(OpenAIDeviceRegistrationField, { props: { modelValue: unsupported } })
    await flushPromises()
    expect(wrapper.get('[data-testid="device-profile-warning"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="device-name"]').element as HTMLInputElement).disabled).toBe(true)
    const savedOS = wrapper.get('[data-testid="device-os-profile"]').find('option[value="Mac OS X|15.1.0"]')
    expect(savedOS.exists()).toBe(true)
    expect((savedOS.element as HTMLOptionElement).disabled).toBe(true)
    expect((wrapper.get('[data-testid="device-architecture"]').find('option[value="arm64"]').element as HTMLOptionElement).disabled).toBe(true)
    await wrapper.get('[data-testid="device-os-profile"]').setValue('Mac OS X|14.0')
    const migrated = wrapper.emitted('update:modelValue')?.at(-1)?.[0] as RegisteredDeviceSettings
    expect(migrated).toMatchObject({
      os: 'Mac OS X',
      osVersion: '14.0',
      architecture: 'arm64',
      terminal: 'iTerm',
    })
    await wrapper.setProps({ modelValue: migrated })
    expect((wrapper.get('[data-testid="device-name"]').element as HTMLInputElement).disabled).toBe(false)
    wrapper.unmount()
  })

  it('exposes only selectors for constrained fields and keeps generated User-Agent read-only', async () => {
    const wrapper = mount(OpenAIDeviceRegistrationField, {
      props: { modelValue: { ...defaultRegisteredDeviceSettings(), mode: 'manual' } },
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="device-os-profile"]').element.tagName).toBe('SELECT')
    expect(wrapper.get('[data-testid="device-architecture"]').element.tagName).toBe('SELECT')
    expect(wrapper.get('[data-testid="device-terminal"]').element.tagName).toBe('SELECT')
    expect(wrapper.get('[data-testid="device-client-type"]').element.tagName).toBe('SELECT')
    expect(wrapper.get('[data-testid="device-version-mode"]').element.tagName).toBe('SELECT')
    expect(wrapper.get('[data-testid="generated-user-agent"]').text()).toContain('codex_cli_rs/0.200.1')
    wrapper.unmount()
  })
})


describe('legacy version floor in the device selector', () => {
  it('does not offer a saved version below the backend minimum and previews the current version', async () => {
    const settings = {
      ...defaultRegisteredDeviceSettings(),
      mode: 'manual' as const,
      clientVersionMode: 'pinned' as const,
      clientVersion: '0.100.0',
    }
    const wrapper = mount(OpenAIDeviceRegistrationField, { props: { modelValue: settings } })
    await flushPromises()
    const versionSelect = wrapper.get('[data-testid="device-version-mode"]')
    expect((versionSelect.element as HTMLSelectElement).value).toBe('latest')
    expect(versionSelect.find('option[value="pinned"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="device-version-warning"]').text()).toContain('below the current minimum')
    expect(wrapper.get('[data-testid="generated-user-agent"]').text()).toContain('codex_cli_rs/0.200.1')
    await wrapper.get('[data-testid="device-name"]').setValue('Migrated workstation')
    const updated = wrapper.emitted('update:modelValue')?.at(-1)?.[0] as RegisteredDeviceSettings
    expect(updated.clientVersionMode).toBe('latest')
    expect(updated.clientVersion).toBe('')
    wrapper.unmount()
  })
})
