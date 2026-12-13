<template>
  <div class="flex flex-wrap items-center gap-2">
    <a
      href="https://chatgpt.com/"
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
      <p>{{ t('admin.accounts.chatgptWebLogin.chooseProfile') }}</p>
      <p role="status" class="rounded-lg bg-gray-100 p-3 dark:bg-dark-700">
        {{ t('admin.accounts.chatgptWebLogin.notConnected') }}
      </p>
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" @click="emit('update:showProfileSettings', false)">
        {{ t('common.close') }}
      </button>
      <a href="https://chatgpt.com/" target="_blank" rel="noopener noreferrer" class="btn btn-primary">
        {{ t('admin.accounts.chatgptWebLogin.openSite') }}
      </a>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'

defineProps<{ showProfileSettings: boolean }>()
const emit = defineEmits<{ 'update:showProfileSettings': [value: boolean] }>()
const { t } = useI18n()
</script>
