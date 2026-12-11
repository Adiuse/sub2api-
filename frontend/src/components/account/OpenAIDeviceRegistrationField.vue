<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600" data-testid="openai-device-registration">
    <h3 class="font-semibold">OpenAI Device Configuration</h3>
    <label class="block">
      <span class="input-label">Device profile</span>
      <select class="input" :value="modelValue.mode" data-testid="device-registration-mode" @change="changeMode">
        <option value="auto">Automatic / observed client</option>
        <option value="manual">Manual / registered device</option>
      </select>
    </label>

    <template v-if="modelValue.mode === 'manual'">
      <label class="block">
        <span class="input-label">Device name (local label)</span>
        <input class="input" maxlength="100" :value="modelValue.name" data-testid="device-name" @input="change('name', $event)" />
      </label>

      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <label class="block">
          <span class="input-label">Client type</span>
          <select class="input" :value="modelValue.client" data-testid="device-client-type" @change="change('client', $event)">
            <option value="codex_cli_rs">Codex CLI</option>
            <option v-if="modelValue.client && modelValue.client !== 'codex_cli_rs'" :value="modelValue.client">Saved client: {{ modelValue.client }}</option>
          </select>
        </label>

        <label class="block">
          <span class="input-label">Operating system profile</span>
          <select class="input" :value="osProfileValue" data-testid="device-os-profile" @change="changeOSProfile">
            <option v-for="profile in osProfiles" :key="profile.value" :value="profile.value">{{ profile.label }}</option>
            <option v-if="!knownOSProfile" :value="osProfileValue">Saved profile: {{ modelValue.os }} {{ modelValue.osVersion }}</option>
          </select>
        </label>

        <label class="block">
          <span class="input-label">Architecture</span>
          <select class="input" :value="modelValue.architecture" data-testid="device-architecture" @change="change('architecture', $event)">
            <option value="x86_64">x86_64 (AMD64)</option>
            <option value="arm64">arm64</option>
            <option v-if="modelValue.architecture && !architectures.includes(modelValue.architecture)" :value="modelValue.architecture">Saved value: {{ modelValue.architecture }}</option>
          </select>
        </label>

        <label class="block">
          <span class="input-label">Client version</span>
          <select class="input" :value="modelValue.clientVersionMode" data-testid="device-version-mode" @change="changeVersionMode">
            <option value="latest" :disabled="modelValue.client !== 'codex_cli_rs'">Latest supported version (server-managed)</option>
            <option v-if="modelValue.clientVersion" value="pinned">Keep saved version ({{ modelValue.clientVersion }})</option>
          </select>
        </label>
      </div>

      <label class="block">
        <span class="input-label">Terminal / environment</span>
        <select class="input" :value="modelValue.terminal" data-testid="device-terminal" @change="change('terminal', $event)">
          <option value="">No terminal suffix</option>
          <option value="xterm-256color">xterm-256color</option>
          <option value="iTerm">iTerm</option>
          <option value="screen">screen</option>
          <option v-if="modelValue.terminal && !terminals.includes(modelValue.terminal)" :value="modelValue.terminal">Saved value: {{ modelValue.terminal }}</option>
        </select>
      </label>

      <div v-if="preview" class="rounded-md bg-gray-50 p-3 dark:bg-dark-700" data-testid="manual-ua-preview">
        <p class="mb-1 text-xs font-medium text-gray-600 dark:text-gray-300">Generated User-Agent preview</p>
        <p class="break-all font-mono text-xs text-gray-700 dark:text-gray-200">{{ preview }}</p>
        <p v-if="modelValue.clientVersionMode === 'latest'" class="mt-2 text-xs text-gray-500 dark:text-gray-400">The backend inserts the current supported version when each request is sent. It follows the server's version synchronization setting.</p>
      </div>
      <p v-else class="text-xs text-amber-700 dark:text-amber-300" data-testid="device-profile-error">{{ previewError }}</p>
    </template>

    <p class="text-xs text-gray-600 dark:text-gray-300">Manual mode selects from known client and device profiles instead of accepting a free-form User-Agent. The backend validates the profile and resolves the current version. Existing saved manual profiles remain readable. TLS, OAuth, installation ID and session settings are independent and are not changed here.</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { buildRegisteredUserAgent, type RegisteredDeviceSettings } from './openaiDeviceSettings'

const props = defineProps<{ modelValue: RegisteredDeviceSettings }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: RegisteredDeviceSettings): void }>()

const osProfiles = [
  { value: 'Ubuntu|22.4.0', label: 'Ubuntu 22.4.0', os: 'Ubuntu', osVersion: '22.4.0' },
  { value: 'Linux|6.8', label: 'Linux 6.8', os: 'Linux', osVersion: '6.8' },
  { value: 'Mac OS X|14.0', label: 'Mac OS X 14.0', os: 'Mac OS X', osVersion: '14.0' },
]
const architectures = ['x86_64', 'arm64']
const terminals = ['xterm-256color', 'iTerm', 'screen']

const osProfileValue = computed(() => `${props.modelValue.os}|${props.modelValue.osVersion}`)
const knownOSProfile = computed(() => osProfiles.some(profile => profile.value === osProfileValue.value))
const preview = computed(() => {
  try {
    return buildRegisteredUserAgent(props.modelValue)
  } catch {
    return ''
  }
})
const previewError = computed(() => {
  try {
    buildRegisteredUserAgent(props.modelValue)
    return ''
  } catch (error) {
    return error instanceof Error ? error.message : 'Choose a supported device profile.'
  }
})

function changeMode(event: Event) {
  const mode = (event.target as HTMLSelectElement).value === 'manual' ? 'manual' : 'auto'
  emit('update:modelValue', { ...props.modelValue, mode })
}

function change(key: Exclude<keyof RegisteredDeviceSettings, 'mode' | 'clientVersionMode'>, event: Event) {
  const value = (event.target as HTMLInputElement | HTMLSelectElement).value
  emit('update:modelValue', { ...props.modelValue, [key]: value })
}

function changeOSProfile(event: Event) {
  const selected = osProfiles.find(profile => profile.value === (event.target as HTMLSelectElement).value)
  if (selected) {
    emit('update:modelValue', { ...props.modelValue, os: selected.os, osVersion: selected.osVersion })
  }
}

function changeVersionMode(event: Event) {
  const clientVersionMode = (event.target as HTMLSelectElement).value === 'pinned' ? 'pinned' : 'latest'
  emit('update:modelValue', {
    ...props.modelValue,
    clientVersionMode,
    clientVersion: clientVersionMode === 'latest' ? '' : props.modelValue.clientVersion,
  })
}
</script>
