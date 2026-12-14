<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.chatgptBrowserAgent.title')"
    width="wide"
    @close="emit('close')"
  >
    <div v-if="account" class="space-y-4 text-sm text-gray-700 dark:text-gray-300">
      <p class="font-medium">{{ account.name }}</p>
      <p>{{ t('admin.accounts.chatgptBrowserAgent.intro') }}</p>

      <div class="grid gap-3 sm:grid-cols-2">
        <label class="block">
          <span class="input-label">{{ t('admin.accounts.chatgptBrowserAgent.browser') }}</span>
          <select v-model="browser" class="input" :disabled="loading || creating">
            <option value="chrome">Google Chrome</option>
            <option value="chromium">Chromium</option>
            <option value="edge">Microsoft Edge</option>
          </select>
        </label>
        <label class="block">
          <span class="input-label">{{ t('admin.accounts.chatgptBrowserAgent.profile') }}</span>
          <input
            v-model.trim="profileId"
            class="input"
            maxlength="32"
            autocomplete="off"
            spellcheck="false"
            :disabled="loading || creating"
            :aria-invalid="!validProfile"
          />
        </label>
      </div>
      <p v-if="!validProfile" class="text-red-600 dark:text-red-400">
        {{ t('admin.accounts.chatgptWebLogin.invalidProfileName') }}
      </p>

      <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-semibold">{{ t('admin.accounts.chatgptBrowserAgent.statusTitle') }}</span>
          <button type="button" class="btn btn-secondary px-3 py-1.5" :disabled="loading" @click="refreshStatus()">
            {{ loading ? t('common.loading') : t('admin.accounts.chatgptBrowserAgent.refresh') }}
          </button>
        </div>
        <p class="mt-2" role="status">{{ statusLabel }}</p>
        <p v-if="status?.state_changed_at" class="mt-1 text-xs text-gray-500">
          {{ new Date(status.state_changed_at).toLocaleString() }}
        </p>
        <template v-if="status">
          <p v-if="status.email" class="mt-2">{{ t('admin.accounts.chatgptBrowserAgent.detectedEmail') }}: <strong>{{ status.email }}</strong></p>
          <p v-if="status.name" class="mt-1">{{ t('admin.accounts.chatgptBrowserAgent.detectedName') }}: <strong>{{ status.name }}</strong></p>
          <p v-if="status.identity_fingerprint" class="mt-1 break-all font-mono text-xs text-gray-500">{{ t('admin.accounts.chatgptBrowserAgent.identityFingerprint') }}: {{ status.identity_fingerprint }}</p>
          <p v-if="['pending_confirmation', 'interaction_required'].includes(status.status)" class="mt-3 rounded-md bg-amber-50 p-3 text-amber-800 dark:bg-amber-900/20 dark:text-amber-200">
            {{ t('admin.accounts.chatgptBrowserAgent.confirmWarning') }}
          </p>
          <div class="mt-3 flex flex-wrap gap-2">
            <button
              v-if="['pending_confirmation', 'interaction_required'].includes(status.status) && status.identity_fingerprint"
              type="button"
              class="btn btn-primary"
              :disabled="confirming"
              @click="confirmIdentity"
            >
              {{ confirming ? t('common.loading') : t('admin.accounts.chatgptBrowserAgent.confirm') }}
            </button>
            <button
              v-if="status"
              type="button"
              class="btn btn-secondary"
              :disabled="revoking"
              @click="revoke"
            >
              {{ revoking ? t('common.loading') : t('admin.accounts.chatgptBrowserAgent.disconnect') }}
            </button>
          </div>
        </template>
      </div>

      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-primary" :disabled="!validProfile || creating" @click="createPairing">
          {{ creating ? t('common.loading') : t('admin.accounts.chatgptBrowserAgent.createPairing') }}
        </button>
      </div>

      <div v-if="pairing" class="space-y-3 rounded-lg border border-blue-200 bg-blue-50 p-3 dark:border-blue-800 dark:bg-blue-950/30">
        <p class="font-semibold text-blue-900 dark:text-blue-100">{{ t('admin.accounts.chatgptBrowserAgent.pairingCode') }}</p>
        <p class="break-all font-mono text-lg tracking-wider text-blue-900 dark:text-blue-100">{{ pairing.pairing_code }}</p>
        <p>{{ t('admin.accounts.chatgptBrowserAgent.expires', { time: new Date(pairing.expires_at).toLocaleTimeString() }) }}</p>
        <p>{{ t('admin.accounts.chatgptBrowserAgent.commandHint') }}</p>
        <pre class="overflow-x-auto rounded-md bg-gray-950 p-3 text-xs text-gray-100"><code>{{ command }}</code></pre>
        <button type="button" class="btn btn-secondary" @click="copyCommand">
          {{ copied ? t('common.copied') : t('admin.accounts.chatgptBrowserAgent.copyCommand') }}
        </button>
        <p class="text-xs">{{ t('admin.accounts.chatgptBrowserAgent.oneTimeWarning') }}</p>
      </div>
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" @click="emit('close')">{{ t('common.close') }}</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api/admin'
import type { Account } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useAppStore } from '@/stores/app'
import type { ChatGPTBrowserAgentPairing, ChatGPTBrowserAgentStatus } from '@/api/admin/accounts'
import { readBrowserSelection } from './chatgptBrowserProfile'

const props = defineProps<{ show: boolean; account: Account | null }>()
const emit = defineEmits<{ close: []; updated: [] }>()
const { t } = useI18n()
const appStore = useAppStore()

const browser = ref<'chrome' | 'chromium' | 'edge'>('chrome')
const profileId = ref('default')
const status = ref<ChatGPTBrowserAgentStatus | null>(null)
const pairing = ref<ChatGPTBrowserAgentPairing | null>(null)
const loading = ref(false)
const creating = ref(false)
const confirming = ref(false)
const revoking = ref(false)
const copied = ref(false)
const validProfile = computed(() => /^[a-z0-9][a-z0-9_-]{0,31}$/.test(profileId.value))
const statusLabel = computed(() => {
  if (!status.value) return t('admin.accounts.chatgptBrowserAgent.notPaired')
  if (status.value.status === 'pairing_pending') return t('admin.accounts.chatgptBrowserAgent.pairingPending')
  const labels: Record<string, string> = {
    pending_identity: 'pendingIdentity',
    identity_pending: 'pendingIdentity',
    paired: 'pendingIdentity',
    agent_offline: 'offline',
    profile_offline: 'profileOffline',
    interaction_required: 'interactionRequired',
    reauth_required: 'reauthRequired',
    protocol_incompatible: 'protocolIncompatible',
    unsupported_upstream_version: 'unsupportedUpstream',
    revoked: 'revoked',
    pending_confirmation: 'pendingConfirmation',
    active: 'active',
    offline: 'offline',
    identity_mismatch: 'identityMismatch'
  }
  return t('admin.accounts.chatgptBrowserAgent.status.' + (labels[status.value.status] || 'offline'))
})
const command = computed(() => {
  if (!pairing.value || !props.account) return ''
  const gateway = window.location.origin
  return `./chatgpt-browser-agent --gateway-url "${gateway}" --browser ${browser.value} --profile ${profileId.value} --pairing-code-prompt`
})

let revision = 0
watch(() => [props.show, props.account?.id] as const, ([visible], _, onCleanup) => {
  revision++
  loading.value = false
  status.value = null
  if (!visible || !props.account) return
  const selection = readBrowserSelection()
  browser.value = selection.browser
  profileId.value = selection.profile
  pairing.value = null
  void refreshStatus()
  const poll = window.setInterval(() => {
    if (!document.hidden && !loading.value && !creating.value && !confirming.value && !revoking.value) {
      void refreshStatus(true)
    }
  }, 10000)
  onCleanup(() => window.clearInterval(poll))
}, { immediate: true })

async function refreshStatus(silent = false) {
  if (!props.account) return
  const current = ++revision
  loading.value = true
  try {
    const result = await adminAPI.accounts.getBrowserAgentStatus(props.account.id)
    if (revision === current) status.value = result.agent
  } catch (error) {
    if (revision === current) {
      status.value = null
      if (!silent) appStore.showError(extractApiErrorMessage(error))
    }
  } finally {
    if (revision === current) loading.value = false
  }
}

async function createPairing() {
  if (!props.account || !validProfile.value) return
  creating.value = true
  copied.value = false
  try {
    pairing.value = await adminAPI.accounts.createBrowserAgentPairing(props.account.id, profileId.value)
    status.value = null
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    creating.value = false
  }
}

async function confirmIdentity() {
  if (!props.account || !status.value?.identity_fingerprint) return
  confirming.value = true
  try {
    await adminAPI.accounts.confirmBrowserAgentIdentity(props.account.id, status.value.identity_fingerprint)
    appStore.showSuccess(t('admin.accounts.chatgptBrowserAgent.confirmed'))
    await refreshStatus()
    emit('updated')
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    confirming.value = false
  }
}

async function revoke() {
  if (!props.account || !window.confirm(t('admin.accounts.chatgptBrowserAgent.revokeConfirm'))) return
  revision++
  loading.value = false
  revoking.value = true
  try {
    await adminAPI.accounts.revokeBrowserAgent(props.account.id)
    status.value = null
    pairing.value = null
    appStore.showSuccess(t('admin.accounts.chatgptBrowserAgent.disconnected'))
    emit('updated')
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    revoking.value = false
  }
}

async function copyCommand() {
  if (!command.value) return
  try {
    await navigator.clipboard.writeText(command.value)
    copied.value = true
  } catch {
    appStore.showError(t('admin.accounts.chatgptBrowserAgent.copyFailed'))
  }
}
</script>
