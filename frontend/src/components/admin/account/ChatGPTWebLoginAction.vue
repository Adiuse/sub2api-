<template>
  <div class="flex flex-wrap items-center gap-2">
    <a
      :href="loginHref"
      target="_blank"
      rel="noopener noreferrer"
      class="btn btn-secondary"
      :title="t('admin.accounts.chatgptWebLogin.notConnected')"
      data-testid="chatgpt-web-local-login"
    >
      {{ t('admin.accounts.chatgptWebLogin.openLogin') }}
    </a>
    <button
      type="button"
      class="btn btn-secondary"
      data-testid="chatgpt-web-profile-settings"
      :aria-expanded="showProfileSettings"
      @click="emit('update:showProfileSettings', true)"
    >
      {{ t('admin.accounts.chatgptWebLogin.profileSettings') }}
    </button>
  </div>
  <BaseDialog
    :show="showProfileSettings"
    :title="t('admin.accounts.chatgptWebLogin.profileSettings')"
    @close="emit('update:showProfileSettings', false)"
  >
    <div class="space-y-3 text-sm text-gray-700 dark:text-gray-300">
      <p>{{ t('admin.accounts.chatgptWebLogin.profileDetails') }}</p>
      <label class="block">
        <span class="input-label">{{ t('admin.accounts.chatgptWebLogin.profileMode') }}</span>
        <select v-model="draft.mode" class="input" data-testid="chatgpt-web-profile-mode">
          <option value="current">{{ t('admin.accounts.chatgptWebLogin.currentProfile') }}</option>
          <option value="dedicated">{{ t('admin.accounts.chatgptWebLogin.dedicatedProfile') }}</option>
        </select>
      </label>
      <template v-if="draft.mode === 'dedicated'">
        <p>{{ t('admin.accounts.chatgptWebLogin.launcherRequired') }}</p>
        <label class="block">
          <span class="input-label">{{ t('admin.accounts.chatgptWebLogin.browser') }}</span>
          <select v-model="draft.browser" class="input" data-testid="chatgpt-web-browser-select">
            <option value="chrome">Google Chrome</option>
            <option value="chromium">Chromium</option>
            <option value="edge">Microsoft Edge</option>
          </select>
        </label>
        <label class="block">
          <span class="input-label">{{ t('admin.accounts.chatgptWebLogin.profileName') }}</span>
          <input
            v-model.trim="draft.profile"
            class="input"
            type="text"
            maxlength="32"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="!validDraft"
            data-testid="chatgpt-web-profile-name"
          />
        </label>
        <p v-if="!validDraft" class="text-red-600 dark:text-red-400">
          {{ t('admin.accounts.chatgptWebLogin.invalidProfileName') }}
        </p>
      </template>
      <p v-else>{{ t('admin.accounts.chatgptWebLogin.chooseProfile') }}</p>
      <p role="status" class="rounded-lg bg-gray-100 p-3 dark:bg-dark-700">
        {{ t('admin.accounts.chatgptWebLogin.notConnected') }}
      </p>
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" @click="emit('update:showProfileSettings', false)">
        {{ t('common.close') }}
      </button>
      <button type="button" class="btn btn-primary" :disabled="!validDraft" data-testid="chatgpt-web-profile-save" @click="save">
        {{ t('common.save') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import {
  browserLoginHref,
  defaultBrowserSelection,
  isValidBrowserSelection,
  readBrowserSelection,
  saveBrowserSelection
} from './chatgptBrowserProfile'

const props = defineProps<{ showProfileSettings: boolean }>()
const emit = defineEmits<{ 'update:showProfileSettings': [value: boolean] }>()
const { t } = useI18n()
const selection = ref(readBrowserSelection())
const draft = ref({ ...selection.value })
const validDraft = computed(() => draft.value.mode === 'current' || isValidBrowserSelection(draft.value))
const loginHref = computed(() => browserLoginHref(selection.value))

watch(() => props.showProfileSettings, (open) => {
  if (open) draft.value = { ...selection.value }
})

function save() {
  if (!validDraft.value) return
  selection.value = draft.value.mode === 'current'
    ? defaultBrowserSelection()
    : { ...draft.value }
  saveBrowserSelection(selection.value)
  emit('update:showProfileSettings', false)
}
</script>
