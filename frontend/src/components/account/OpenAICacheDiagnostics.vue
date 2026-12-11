<template>
  <section class="card space-y-3 p-4" data-testid="openai-cache-diagnostics">
    <div class="flex items-center justify-between gap-3">
      <div><h3 class="font-semibold">OpenAI Cache &amp; Client Statistics</h3><p class="text-xs text-gray-600 dark:text-gray-300">Last 7 calendar days (UTC)</p></div>
      <button type="button" class="btn btn-secondary" data-testid="load-cache-statistics" :disabled="loading" @click="load">{{ loading ? 'Loading...' : 'Load / Refresh' }}</button>
    </div>
    <p v-if="error" class="text-sm text-red-600 dark:text-red-400" data-testid="statistics-error">Statistics unavailable or inconsistent.</p>
    <template v-if="stats">
      <div class="grid grid-cols-2 gap-3">
        <div><p class="text-xs text-gray-600 dark:text-gray-300">Cache read tokens</p><p class="text-xl font-semibold">{{ stats.cacheRead.toLocaleString() }}</p></div>
        <div><p class="text-xs text-gray-600 dark:text-gray-300">Token cache hit rate</p><p class="text-xl font-semibold" data-testid="cache-hit-rate">{{ stats.hitRate === null ? 'N/A' : stats.hitRate.toFixed(2) + '%' }}</p></div>
        <div><p class="text-xs text-gray-600 dark:text-gray-300">Uncached input</p><p>{{ stats.uncachedInput.toLocaleString() }}</p></div>
        <div><p class="text-xs text-gray-600 dark:text-gray-300">Cache creation</p><p>{{ stats.cacheCreation.toLocaleString() }}</p></div>
      </div>
      <p class="text-xs text-gray-600 dark:text-gray-300">Based on recorded token counts, not a request-based hit rate.</p>
    </template>
    <div class="border-t border-gray-200 pt-3 dark:border-dark-600">
      <p class="text-sm font-medium">Most recent logged client OS in this period</p><p data-testid="reported-client-os">{{ clientOS }}</p>
      <p v-if="observedAt" class="text-xs text-gray-600 dark:text-gray-300">Recorded: {{ observedAt }}</p>
      <p class="text-xs text-gray-600 dark:text-gray-300">From incoming User-Agent. Not verified hardware or the upstream TLS identity.</p>
    </div>
  </section>
</template>
<script setup lang="ts">
import { ref, watch, onBeforeUnmount } from 'vue'
import { adminUsageAPI } from '@/api/admin/usage'
import { calculateCacheStatistics, reportedClientOS, sevenDayUTCWindow } from './openaiAdvancedSettings'
const props = defineProps<{ accountId: number }>()
const loading = ref(false)
const error = ref(false)
const clientOS = ref('Not loaded')
const observedAt = ref('')
const stats = ref<ReturnType<typeof calculateCacheStatistics>>(null)
let generation = 0
let controller: AbortController | undefined
function reset() {
  generation++
  controller?.abort()
  controller = undefined
  loading.value = false
  error.value = false
  stats.value = null
  clientOS.value = 'Not loaded'
  observedAt.value = ''
}
watch(() => props.accountId, reset, { flush: 'sync' })
onBeforeUnmount(reset)
async function load() {
  if (loading.value || !Number.isSafeInteger(props.accountId) || props.accountId <= 0) return
  reset()
  const id = props.accountId
  const current = generation
  const abort = new AbortController()
  controller = abort
  loading.value = true
  const active = () => current === generation && props.accountId === id && !abort.signal.aborted
  const params = { account_id: id, ...sevenDayUTCWindow() }
  try {
    // The stats API has no response account ID. The backend filters by account_id.
    // If the log response contradicts that filter, suppress both results.
    const [summary, logs] = await Promise.allSettled([
      adminUsageAPI.getStats({ ...params, nocache: 1 }),
      adminUsageAPI.list({ ...params, page: 1, page_size: 1, sort_by: 'created_at', sort_order: 'desc' }, { signal: abort.signal })
    ])
    if (!active()) return
    if (logs.status !== 'fulfilled' || !Array.isArray(logs.value?.items) || logs.value.items.some(row => !row || row.account_id !== id)) {
      error.value = true
      clientOS.value = 'Unavailable'
      return
    }
    const row = logs.value.items[0]
    if (row) {
      clientOS.value = reportedClientOS(row.user_agent)
      observedAt.value = typeof row.created_at === 'string' ? row.created_at : ''
    } else clientOS.value = 'Unknown / No recorded requests'
    if (summary.status === 'fulfilled' && summary.value) {
      const value = calculateCacheStatistics(summary.value.total_input_tokens, summary.value.total_cache_read_tokens, summary.value.total_cache_creation_tokens)
      if (value && (row || value.totalInput === 0)) stats.value = value
      else error.value = true
    } else error.value = true
  } catch {
    if (active()) { stats.value = null; error.value = true }
  } finally {
    if (active()) { loading.value = false; controller = undefined }
  }
}
</script>
