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

      <p>{{ t('admin.accounts.chatgptBrowserAgent.dedicated') }}</p>
      <div v-if="!status && !pairing" class="grid gap-3 sm:grid-cols-2">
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
        <label v-for="field in fields" :key="field" class="block">
          <span class="input-label">{{ t('admin.accounts.chatgptBrowserAgent.' + field) }}</span>
          <input v-model.trim="overrides[field]" class="input" autocomplete="off" :disabled="creating || loading"
            :placeholder="field === 'proxy' ? 'http://host:port / socks5://host:port' : 'Native'" />
        </label>
      </div>
      <p v-if="!status && !pairing && !validProfile" class="text-red-600 dark:text-red-400">
        {{ t('admin.accounts.chatgptBrowserAgent.invalidSettings') }}
      </p>

      <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-semibold">{{ t('admin.accounts.chatgptBrowserAgent.statusTitle') }}</span>
          <button type="button" class="btn btn-secondary px-3 py-1.5" :disabled="loading || creating || revoking" @click="refreshStatus()">
            {{ loading ? t('common.loading') : t('admin.accounts.chatgptBrowserAgent.refresh') }}
          </button>
        </div>
        <p class="mt-2" role="status">{{ statusLabel }}</p>
        <p v-if="status?.state_changed_at" class="mt-1 text-xs text-gray-500">
          {{ new Date(status.state_changed_at).toLocaleString() }}
        </p>
        <template v-if="status">
          <p>{{ t(status.local_tools_enabled ? 'admin.accounts.chatgptBrowserAgent.localToolsEnabled' : 'admin.accounts.chatgptBrowserAgent.localToolsDisabled') }}</p>
          <p>{{ t('admin.accounts.chatgptBrowserAgent.profile') }} · {{ status.profile_id }}</p>
          <template v-if="status.settings">
            <p>{{ status.settings.browser }}</p>
            <p v-for="field in fields" :key="field">{{ t('admin.accounts.chatgptBrowserAgent.' + field) }} · {{ status.settings[field] || 'Native' }}</p>
            <pre class="overflow-x-auto text-xs">{{ launchCommand(origin, status.profile_id, status.settings, false) }}</pre>
          </template>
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

      <section v-if="status?.online && status.dot_ui_probe_enabled" class="space-y-2 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <p class="font-semibold">{{ t('admin.accounts.chatgptBrowserAgent.dotProbeTitle') }}</p>
        <p class="text-xs">{{ t('admin.accounts.chatgptBrowserAgent.dotProbeHint') }}</p>
        <label class="block">
          <span class="input-label">{{ t('admin.accounts.chatgptBrowserAgent.dotPageId') }}</span>
          <input v-model.trim="dotId" class="input" maxlength="129" autocomplete="off" spellcheck="false"
            placeholder="owner~dot" :disabled="probePending || revoking" />
        </label>
        <button type="button" class="btn btn-secondary" :disabled="!validDotId || probePending || revoking" @click="probeDotUI">
          {{ probePending ? t('common.loading') : t('admin.accounts.chatgptBrowserAgent.dotProbeAction') }}
        </button>
        <div v-if="dotProbeResult" role="status" class="text-sm space-y-1">
          <p>{{ t('admin.accounts.chatgptBrowserAgent.dotProbeReady') }}</p>
          <p>{{ t(dotProbeResult.draft_present ? 'admin.accounts.chatgptBrowserAgent.dotProbeDraft' : 'admin.accounts.chatgptBrowserAgent.dotProbeEmpty') }}</p>
          <p class="font-medium">{{ t('admin.accounts.chatgptBrowserAgent.dotProbeUnverified') }}</p>
        </div>
      </section>

      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-primary" v-if="!status && !pairing" :disabled="!validProfile || creating || loading || revoking" @click="createPairing">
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
import type { ChatGPTBrowserAgentPairing, ChatGPTBrowserAgentStatus, DotUIProbeResult } from '@/api/admin/accounts'
import { launchCommand, validLaunch } from './browserLaunch'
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
const dotId = ref('')
const probePending = ref(false)
const dotProbeResult = ref<DotUIProbeResult | null>(null)
const validDotId = computed(() => /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(dotId.value))
let probeEpoch = 0
watch(dotId, () => { probeEpoch++; probePending.value = false; dotProbeResult.value = null }, { flush: 'sync' })
watch(() => [status.value?.agent_id, status.value?.profile_id, status.value?.online] as const, ([agent, profile, online], previous) => {
  if (!online || (previous && (agent !== previous[0] || profile !== previous[1]))) {
    probeEpoch++
    probePending.value = false
    dotProbeResult.value = null
  }
})
const origin = window.location.origin
const fields = ['user_agent', 'locale', 'timezone', 'proxy'] as const
const defaults = () => ({ user_agent: '', locale: '', timezone: '', proxy: '' })
const overrides = ref(defaults())
const settings = computed(() => ({ browser: browser.value, ...overrides.value }))
const validProfile = computed(() => validLaunch(profileId.value, settings.value))
watch([browser, profileId], () => { overrides.value = defaults() }, { flush: 'sync' })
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
const command = ref('')

let revision = 0
watch(() => [props.show, props.account?.id] as const, ([visible], _, onCleanup) => {
  revision++
  probeEpoch++
  dotId.value = ''
  probePending.value = false
  dotProbeResult.value = null
  loading.value = false
  status.value = null
  if (!visible || !props.account) return
  overrides.value = defaults()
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
    if (revision === current) {
      status.value = result.agent
      if (result.agent?.status !== 'pairing_pending') pairing.value = null
    }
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
  const current = ++revision
  const snapshot = settings.value
  const profile = profileId.value
  creating.value = true
  copied.value = false
  try {
    const issued = await adminAPI.accounts.createBrowserAgentPairing(props.account.id, profile, snapshot)
    if (current !== revision) return
    command.value = launchCommand(origin, profile, snapshot, true)
    pairing.value = issued
    await refreshStatus()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error))
  } finally {
    creating.value = false
  }
}

async function probeDotUI() {
  if (!props.account || !status.value?.online || !status.value.dot_ui_probe_enabled || !validDotId.value || probePending.value || revoking.value) return
  const accountId = props.account.id
  const target = dotId.value
  const epoch = ++probeEpoch
  probePending.value = true
  dotProbeResult.value = null
  try {
    const result = await adminAPI.accounts.probeBrowserAgentDotUI(accountId, target)
    if (probeEpoch !== epoch || !props.show || props.account?.id !== accountId || !status.value?.online) return
    if (result.dot_id !== target || !result.page_ready || !result.composer_available || result.room_verified !== false || result.delivery_verified !== false) {
      appStore.showError(t('admin.accounts.chatgptBrowserAgent.dotProbeInvalid'))
      return
    }
    dotProbeResult.value = result
  } catch (error) {
    if (probeEpoch === epoch && props.show && props.account?.id === accountId) appStore.showError(extractApiErrorMessage(error))
  } finally {
    if (probeEpoch === epoch) probePending.value = false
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
  probeEpoch++
  probePending.value = false
  dotProbeResult.value = null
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
