<template>
  <section class="space-y-3 rounded-lg border border-gray-200 p-4 dark:border-dark-600" data-testid="openai-advanced-connection">
    <h3 class="font-semibold">OpenAI Advanced Connection</h3>
    <label class="flex items-center justify-between gap-4">
      <span>TLS Fingerprint (OAuth HTTP only)</span>
      <span class="relative inline-flex shrink-0">
        <input
          type="checkbox"
          role="switch"
          class="sr-only openai-tls-toggle-input"
          aria-label="Enable OpenAI TLS fingerprint"
          data-testid="openai-tls-enabled"
          :checked="modelValue.enabled"
          @change="changeEnabled"
        />
        <span
          aria-hidden="true"
          class="openai-tls-toggle-track"
        >
          <span class="openai-tls-toggle-thumb" />
        </span>
      </span>
    </label>
    <p class="text-xs text-gray-600 dark:text-gray-300">Disabled by default for new accounts. Standard HTTPS remains encrypted.</p>
    <label v-if="modelValue.enabled" class="block">
      <span class="input-label">TLS Fingerprint Profile</span>
      <select class="input" data-testid="openai-tls-profile" :value="modelValue.profileId" @change="changeProfile">
        <option :value="0">Default (Codex)</option>
        <option v-if="profiles.length || modelValue.profileId === -1" :value="-1">Random profile</option>
        <option v-if="missingProfile" :value="modelValue.profileId">Configured profile #{{ modelValue.profileId }} (unavailable)</option>
        <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
      </select>
    </label>
    <p v-if="modelValue.enabled && (missingProfile || (modelValue.profileId === -1 && profiles.length === 0))" class="text-xs text-amber-700 dark:text-amber-300" data-testid="profile-warning">
      Profile not listed. If the backend cannot resolve it, it falls back to the built-in Codex profile. A failed list request may also cause this warning.
    </p>
    <div class="border-t border-gray-200 pt-3 text-sm dark:border-dark-600">Prompt Cache Retention: Automatic / Upstream</div>
    <p class="text-xs text-gray-600 dark:text-gray-300">No forced cache TTL. WebSocket may use a separate transport. Existing connection settings are independent.</p>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import type { OpenAITLSSettings } from './openaiAdvancedSettings'
const props = defineProps<{ modelValue: OpenAITLSSettings; profiles: Array<{ id: number; name: string }> }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: OpenAITLSSettings): void }>()
const missingProfile = computed(() => props.modelValue.profileId > 0 && !props.profiles.some(p => p.id === props.modelValue.profileId))
function changeEnabled(event: Event) {
  const enabled = (event.target as HTMLInputElement).checked
  emit('update:modelValue', { enabled, profileId: enabled ? props.modelValue.profileId : 0 })
}
function changeProfile(event: Event) {
  if (!props.modelValue.enabled) return
  const id = Number((event.target as HTMLSelectElement).value)
  if (id !== 0 && id !== -1 && !props.profiles.some(p => p.id === id)) return
  emit('update:modelValue', { enabled: true, profileId: id })
}
</script>

<style scoped>
.openai-tls-toggle-track {
  display: inline-flex;
  align-items: center;
  width: 44px;
  height: 24px;
  padding: 3px;
  box-sizing: border-box;
  border-radius: 9999px;
  background-color: #64748b;
  cursor: pointer;
  transition: background-color 150ms ease;
}

.openai-tls-toggle-thumb {
  display: block;
  width: 18px;
  height: 18px;
  flex-shrink: 0;
  border-radius: 9999px;
  background-color: #ffffff;
  box-shadow: 0 1px 3px rgb(0 0 0 / 20%);
  transition: transform 150ms ease;
}

.openai-tls-toggle-input:checked
  + .openai-tls-toggle-track {
  background-color: #2563eb;
}

.openai-tls-toggle-input:checked
  + .openai-tls-toggle-track
  .openai-tls-toggle-thumb {
  transform: translateX(20px);
}

.openai-tls-toggle-input:focus-visible
  + .openai-tls-toggle-track {
  outline: 2px solid #60a5fa;
  outline-offset: 3px;
}

.openai-tls-toggle-input:disabled
  + .openai-tls-toggle-track {
  opacity: 0.5;
  cursor: not-allowed;
}

@media (prefers-reduced-motion: reduce) {
  .openai-tls-toggle-track,
  .openai-tls-toggle-thumb {
    transition: none;
  }
}
</style>
