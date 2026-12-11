<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600" data-testid="openai-device-registration">
    <div>
      <h3 class="font-semibold">OpenAI Device Configuration</h3>
      <p class="mt-1 text-xs text-gray-600 dark:text-gray-300">Configure the identity sent to OpenAI. This does not detect or change the physical device running the admin panel.</p>
    </div>

    <label class="block">
      <span class="input-label">Identity mode</span>
      <select class="input" :value="modelValue.mode" data-testid="device-registration-mode" :disabled="settingsLoading || (!settingsReady && modelValue.mode !== 'manual')" @change="changeMode">
        <option value="auto">Automatic / existing account identity</option>
        <option value="manual" :disabled="!settingsReady">Manual / selected profile</option>
      </select>
    </label>

    <p v-if="settingsLoading" class="text-xs text-gray-500" data-testid="device-settings-loading">Loading server-supported Codex profiles…</p>
    <p v-else-if="settingsError" class="text-xs text-amber-700 dark:text-amber-300" data-testid="device-settings-error">{{ settingsError }}</p>

    <template v-if="modelValue.mode === 'manual'">
      <div class="border-t border-gray-200 pt-3 dark:border-dark-600">
        <h4 class="text-sm font-semibold">Device Profile</h4>
        <label class="mt-2 block">
          <span class="input-label">Device name (local label)</span>
          <input class="input" maxlength="100" :value="modelValue.name" :disabled="settingsLoading || !settingsReady || !profileSupported" data-testid="device-name" @input="change('name', $event)" />
        </label>

        <div class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label class="block">
            <span class="input-label">Operating system</span>
            <select class="input" :value="osProfileValue" data-testid="device-os-profile" :disabled="settingsLoading || !settingsReady" @change="changeOSProfile">
              <option v-for="profile in operatingSystemOptions" :key="profile.value" :value="profile.value">{{ profile.label }}</option>
              <option v-if="!knownOSProfile" :value="osProfileValue" disabled>Saved profile: {{ modelValue.os }} {{ modelValue.osVersion }}</option>
            </select>
          </label>

          <label class="block">
            <span class="input-label">Architecture</span>
            <select class="input" :value="modelValue.architecture" data-testid="device-architecture" :disabled="settingsLoading || !settingsReady" @change="changeArchitecture">
              <option v-for="architecture in architectureOptions" :key="architecture" :value="architecture">{{ architectureLabel(architecture) }}</option>
              <option v-if="modelValue.architecture && !architectureOptions.includes(modelValue.architecture)" :value="modelValue.architecture" disabled>Saved value: {{ modelValue.architecture }}</option>
            </select>
          </label>

          <label class="block sm:col-span-2">
            <span class="input-label">Terminal / environment</span>
            <select class="input" :value="modelValue.terminal" data-testid="device-terminal" :disabled="settingsLoading || !settingsReady" @change="changeTerminal">
              <option v-for="terminal in terminalOptions" :key="terminal" :value="terminal">{{ terminalLabel(terminal) }}</option>
              <option v-if="!terminalOptions.includes(modelValue.terminal)" :value="modelValue.terminal" disabled>Saved value: {{ modelValue.terminal || 'No suffix' }}</option>
            </select>
          </label>
        </div>

        <p v-if="!settingsLoading && !profileSupported" class="mt-2 text-xs text-amber-700 dark:text-amber-300" data-testid="device-profile-warning">This saved combination is not in the backend-supported profile catalogue. Select a supported combination before relying on this profile.</p>
      </div>

      <div class="border-t border-gray-200 pt-3 dark:border-dark-600">
        <h4 class="text-sm font-semibold">Client Profile</h4>
        <div class="mt-2 grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label class="block">
            <span class="input-label">Client type</span>
            <select class="input" :value="modelValue.client" data-testid="device-client-type" :disabled="settingsLoading || !settingsReady || !profileSupported" @change="changeClient">
              <option value="codex_cli_rs">Codex CLI</option>
              <option v-if="modelValue.client && modelValue.client !== 'codex_cli_rs'" :value="modelValue.client">Saved legacy client: {{ modelValue.client }}</option>
            </select>
          </label>

          <label class="block">
            <span class="input-label">Client version</span>
            <select class="input" :value="displayedVersionMode" data-testid="device-version-mode" :disabled="settingsLoading || !settingsReady || !profileSupported" @change="changeVersionMode">
              <option value="latest">Server-selected supported version ({{ effectiveVersion || 'unavailable' }})</option>
              <option v-if="modelValue.clientVersion && legacyVersionSupported" value="pinned">Saved legacy version ({{ modelValue.clientVersion }})</option>
            </select>
          </label>
        </div>
        <p class="mt-2 text-xs text-gray-600 dark:text-gray-300">New profiles always use the server's effective Codex version: administrator override, latest synced stable release, or built-in fallback. The backend resolves it again for every request.</p>
        <p v-if="modelValue.clientVersionMode === 'pinned' && !legacyVersionSupported" class="mt-2 text-xs text-amber-700 dark:text-amber-300" data-testid="device-version-warning">The saved version ({{ modelValue.clientVersion }}) is below the current minimum ({{ minimumVersion }}) and is intentionally omitted from the version selector. The backend will use its current supported version.</p>
      </div>

      <div class="border-t border-gray-200 pt-3 dark:border-dark-600">
        <h4 class="text-sm font-semibold">Generated User-Agent</h4>
        <div v-if="preview" class="mt-2 rounded-md bg-gray-50 p-3 dark:bg-dark-700" data-testid="generated-user-agent">
          <p class="break-all font-mono text-xs text-gray-700 dark:text-gray-200">{{ preview }}</p>
          <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">Read-only preview. The backend generates the outbound User-Agent using the current server version at request time.</p>
        </div>
        <p v-else class="mt-2 text-xs text-amber-700 dark:text-amber-300" data-testid="device-profile-error">{{ previewError }}</p>
      </div>
    </template>

    <p class="text-xs text-gray-600 dark:text-gray-300">Manual mode uses only exact device-profile combinations approved by the backend catalogue. Existing legacy settings remain readable. TLS fingerprint, OAuth credentials, installation ID and session settings are independent and are not changed here.</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { adminAPI } from '@/api/admin'
import type { OpenAICodexDeviceProfile } from '@/api/admin/settings'
import { buildRegisteredUserAgent, type RegisteredDeviceSettings } from './openaiDeviceSettings'

const props = defineProps<{ modelValue: RegisteredDeviceSettings }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: RegisteredDeviceSettings): void }>()

const deviceProfiles = ref<OpenAICodexDeviceProfile[]>([])
const effectiveVersion = ref('')
const minimumVersion = ref('')
const settingsLoading = ref(true)
const settingsError = ref('')

const settingsReady = computed(() =>
  deviceProfiles.value.length > 0 &&
  versionAtLeast(effectiveVersion.value, minimumVersion.value)
)

const operatingSystemOptions = computed(() => {
  const options = new Map<string, { value: string; label: string }>()
  for (const profile of deviceProfiles.value) {
    const value = `${profile.os}|${profile.os_version}`
    options.set(value, { value, label: `${profile.os} ${profile.os_version}` })
  }
  return [...options.values()]
})

const osProfileValue = computed(() => `${props.modelValue.os}|${props.modelValue.osVersion}`)
const knownOSProfile = computed(() => operatingSystemOptions.value.some(profile => profile.value === osProfileValue.value))
const architectureOptions = computed(() => [...new Set(
  deviceProfiles.value
    .filter(profile => `${profile.os}|${profile.os_version}` === osProfileValue.value)
    .map(profile => profile.architecture)
)])
const terminalOptions = computed(() => [...new Set(
  deviceProfiles.value
    .filter(profile =>
      `${profile.os}|${profile.os_version}` === osProfileValue.value &&
      profile.architecture === props.modelValue.architecture
    )
    .map(profile => profile.terminal)
)])
function isSupportedProfile(value: RegisteredDeviceSettings): boolean {
  return deviceProfiles.value.some(profile =>
    profile.os === value.os &&
    profile.os_version === value.osVersion &&
    profile.architecture === value.architecture &&
    profile.terminal === value.terminal
  )
}

const profileSupported = computed(() => isSupportedProfile(props.modelValue))

function versionAtLeast(version: string, minimum: string): boolean {
  const parse = (value: string) => {
    if (!/^[0-9]+(\.[0-9]+){1,3}(-[0-9A-Za-z.]+)?$/.test(value)) return null
    return value.split('-')[0].split('.').map(Number)
  }
  const candidate = parse(version)
  const floor = parse(minimum)
  if (!candidate || !floor) return false
  for (let index = 0; index < Math.max(candidate.length, floor.length); index++) {
    const left = candidate[index] ?? 0
    const right = floor[index] ?? 0
    if (left !== right) return left > right
  }
  return !version.includes('-') || minimum.includes('-')
}

const legacyVersionSupported = computed(() =>
  Boolean(props.modelValue.clientVersion) &&
  versionAtLeast(props.modelValue.clientVersion, minimumVersion.value)
)
const displayedVersionMode = computed(() =>
  props.modelValue.clientVersionMode === 'pinned' && !legacyVersionSupported.value
    ? 'latest'
    : props.modelValue.clientVersionMode
)
const previewVersion = computed(() =>
  props.modelValue.clientVersionMode === 'pinned' && legacyVersionSupported.value
    ? props.modelValue.clientVersion
    : effectiveVersion.value
)
const preview = computed(() => {
  if (props.modelValue.mode !== 'manual' || !profileSupported.value || !settingsReady.value) return ''
  try {
    const settings = legacyVersionSupported.value
      ? props.modelValue
      : { ...props.modelValue, clientVersionMode: 'latest' as const, clientVersion: '' }
    return buildRegisteredUserAgent(settings, previewVersion.value)
  } catch {
    return ''
  }
})
const previewError = computed(() => {
  if (settingsLoading.value) return 'Loading the server-supported profile and version catalogue.'
  if (!settingsReady.value) return settingsError.value || 'The backend-supported profile catalogue is unavailable.'
  if (!profileSupported.value) return 'Select an operating-system, architecture and terminal combination from the supported profile list.'
  if (!preview.value) return 'A valid server-selected Codex client version is not available.'
  return ''
})

onMounted(async () => {
  try {
    const settings = await adminAPI.settings.getSettings()
    deviceProfiles.value = Array.isArray(settings.openai_codex_device_profiles)
      ? settings.openai_codex_device_profiles
      : []
    effectiveVersion.value = settings.openai_codex_effective_client_version || ''
    minimumVersion.value = settings.openai_codex_minimum_client_version || ''
    if (!deviceProfiles.value.length || !versionAtLeast(effectiveVersion.value, minimumVersion.value)) {
      settingsError.value = 'The backend did not return supported Codex profiles and a client version at or above the minimum.'
    }
  } catch {
    settingsError.value = 'Could not load the backend-supported Codex profile and version catalogue.'
  } finally {
    settingsLoading.value = false
  }
})

function emitUpdate(value: RegisteredDeviceSettings) {
  const next = { ...value }
  if (minimumVersion.value && next.clientVersionMode === 'pinned' &&
      !versionAtLeast(next.clientVersion, minimumVersion.value) && isSupportedProfile(next)) {
    next.clientVersionMode = 'latest'
    next.clientVersion = ''
  }
  emit('update:modelValue', next)
}

function changeMode(event: Event) {
  const mode = (event.target as HTMLSelectElement).value === 'manual' ? 'manual' : 'auto'
  if (mode === 'manual' && !profileSupported.value && deviceProfiles.value.length > 0) {
    const first = deviceProfiles.value[0]
    emitUpdate({
      ...props.modelValue,
      mode,
      os: first.os,
      osVersion: first.os_version,
      architecture: first.architecture,
      terminal: first.terminal,
    })
    return
  }
  emitUpdate({ ...props.modelValue, mode })
}

function change(key: 'name', event: Event) {
  emitUpdate({ ...props.modelValue, [key]: (event.target as HTMLInputElement).value })
}

function changeOSProfile(event: Event) {
  const selected = deviceProfiles.value.find(profile =>
    `${profile.os}|${profile.os_version}` === (event.target as HTMLSelectElement).value
  )
  if (selected) {
    emitUpdate({
      ...props.modelValue,
      os: selected.os,
      osVersion: selected.os_version,
      architecture: selected.architecture,
      terminal: selected.terminal,
    })
  }
}

function changeArchitecture(event: Event) {
  const architecture = (event.target as HTMLSelectElement).value
  const selected = deviceProfiles.value.find(profile =>
    `${profile.os}|${profile.os_version}` === osProfileValue.value &&
    profile.architecture === architecture
  )
  if (selected) {
    emitUpdate({ ...props.modelValue, architecture: selected.architecture, terminal: selected.terminal })
  }
}

function changeTerminal(event: Event) {
  const terminal = (event.target as HTMLSelectElement).value
  const selected = deviceProfiles.value.find(profile =>
    `${profile.os}|${profile.os_version}` === osProfileValue.value &&
    profile.architecture === props.modelValue.architecture &&
    profile.terminal === terminal
  )
  if (selected) emitUpdate({ ...props.modelValue, terminal: selected.terminal })
}

function changeClient(event: Event) {
  emitUpdate({ ...props.modelValue, client: (event.target as HTMLSelectElement).value })
}

function changeVersionMode(event: Event) {
  const clientVersionMode = (event.target as HTMLSelectElement).value === 'pinned' && legacyVersionSupported.value
    ? 'pinned'
    : 'latest'
  emitUpdate({
    ...props.modelValue,
    clientVersionMode,
    clientVersion: clientVersionMode === 'latest' ? '' : props.modelValue.clientVersion,
  })
}

function architectureLabel(value: string): string {
  return value === 'x86_64' ? 'x86_64 (AMD64)' : value
}

function terminalLabel(value: string): string {
  if (!value) return 'No terminal suffix'
  if (value === 'WindowsTerminal') return 'Windows Terminal'
  return value
}
</script>
