<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600" data-testid="openai-device-registration">
    <h3 class="font-semibold">Device &amp; Client Information</h3>
    <label class="block">
      <span class="input-label">Registration mode</span>
      <select class="input" :value="modelValue.mode" data-testid="device-registration-mode" @change="changeMode">
        <option value="auto">Automatic / observed client</option>
        <option value="manual">Manual / registered device</option>
      </select>
    </label>
    <template v-if="modelValue.mode === 'manual'">
      <label class="block"><span class="input-label">Device name</span>
        <input class="input" maxlength="100" :value="modelValue.name" data-testid="device-name" @input="change('name', $event)" />
      </label>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <label class="block"><span class="input-label">Operating system</span>
          <input class="input" :value="modelValue.os" @input="change('os', $event)" />
        </label>
        <label class="block"><span class="input-label">CPU architecture</span>
          <input class="input" :value="modelValue.architecture" @input="change('architecture', $event)" />
        </label>
        <label class="block"><span class="input-label">OS version</span>
          <input class="input" :value="modelValue.osVersion" @input="change('osVersion', $event)" />
        </label>
        <label class="block"><span class="input-label">Client version</span>
          <input class="input" maxlength="64" :value="modelValue.clientVersion" @input="change('clientVersion', $event)" />
        </label>
      </div>
      <label class="block"><span class="input-label">Client name (from your client User-Agent)</span>
        <input class="input" :value="modelValue.client" @input="change('client', $event)" />
      </label>
      <label class="block"><span class="input-label">Terminal / User-Agent suffix (optional)</span>
        <input class="input" :value="modelValue.terminal" @input="change('terminal', $event)" />
      </label>
      <p v-if="preview" class="break-all text-xs text-gray-600 dark:text-gray-300" data-testid="manual-ua-preview">Configured User-Agent: {{ preview }}</p>
      <p v-else class="text-xs text-amber-700 dark:text-amber-300">Complete the client product, version, OS and architecture to apply manual mode.</p>
    </template>
    <p class="text-xs text-gray-600 dark:text-gray-300">Manual mode supplies the configured client User-Agent to the existing outbound identity resolver. Existing compatibility checks, ForceCodexCLI and separate TLS/session settings still apply. Automatic mode restores existing account/global settings.</p>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { buildRegisteredUserAgent, type RegisteredDeviceSettings } from './openaiDeviceSettings'
const props = defineProps<{ modelValue: RegisteredDeviceSettings }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: RegisteredDeviceSettings): void }>()
const preview = computed(() => { try { return buildRegisteredUserAgent(props.modelValue) } catch { return '' } })
function changeMode(event: Event) {
  const mode = (event.target as HTMLSelectElement).value === 'manual' ? 'manual' : 'auto'
  emit('update:modelValue', { ...props.modelValue, mode })
}
function change(key: Exclude<keyof RegisteredDeviceSettings, 'mode'>, event: Event) {
  const value = (event.target as HTMLInputElement | HTMLSelectElement).value
  emit('update:modelValue', { ...props.modelValue, [key]: value })
}
</script>
