import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import OpenAIAdvancedConnectionField from './OpenAIAdvancedConnectionField.vue'
import OpenAICacheDiagnostics from './OpenAICacheDiagnostics.vue'
import { adminUsageAPI } from '@/api/admin/usage'
import { defaultOpenAITLSSettings, supportsOpenAITLS, readOpenAITLSSettings, writeOpenAITLSSettings, applyCreateOpenAITLSSettings, calculateCacheStatistics, reportedClientOS, sevenDayUTCWindow } from './openaiAdvancedSettings'
vi.mock('@/api/admin/usage', () => ({ adminUsageAPI: { getStats: vi.fn(), list: vi.fn() } }))
const summary = (input = 200, read = 750, creation = 50) => ({ total_input_tokens: input, total_cache_read_tokens: read, total_cache_creation_tokens: creation }) as Awaited<ReturnType<typeof adminUsageAPI.getStats>>
const logs = (id: number, os = 'Linux') => ({ items: [{ account_id: id, user_agent: os, created_at: '2026-12-10T12:00:00Z' }] }) as unknown as Awaited<ReturnType<typeof adminUsageAPI.list>>
function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: Error) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
beforeEach(() => { vi.resetAllMocks() })
describe('OpenAI TLS policy', () => {
  it('only supports OpenAI OAuth and defaults off', () => {
    expect(supportsOpenAITLS('openai', 'oauth')).toBe(true)
    for (const [platform, type] of [['openai','apikey'],['openai','setup-token'],['anthropic','oauth'],['deepseek','apikey']]) expect(supportsOpenAITLS(platform,type)).toBe(false)
    expect(readOpenAITLSSettings()).toEqual(defaultOpenAITLSSettings())
    for (const enabled of ['true', 1, false, null]) expect(readOpenAITLSSettings({ enable_tls_fingerprint: enabled, tls_fingerprint_profile_id: 8 })).toEqual(defaultOpenAITLSSettings())
  })
  it('round-trips explicit default, random and custom profiles', () => {
    for (const profileId of [0, -1, 8]) {
      const extra: Record<string, unknown> = { unrelated: 'keep' }
      writeOpenAITLSSettings(extra, { enabled: true, profileId })
      expect(readOpenAITLSSettings(JSON.parse(JSON.stringify(extra)))).toEqual({ enabled: true, profileId })
      expect(extra.unrelated).toBe('keep')
    }
    for (const id of [-2, 1.5, '8', null, NaN, Infinity]) expect(readOpenAITLSSettings({ enable_tls_fingerprint: true, tls_fingerprint_profile_id: id }).profileId).toBe(0)
  })
  it('omits untouched import settings, preserves existing through merge, and explicitly disables', () => {
    const existing = { enable_tls_fingerprint: true, tls_fingerprint_profile_id: 8, unrelated: 'keep' }
    const incoming: Record<string, unknown> = { enable_tls_fingerprint: true, tls_fingerprint_profile_id: 5, another: 3 }
    applyCreateOpenAITLSSettings(incoming, defaultOpenAITLSSettings(), false)
    expect({ ...existing, ...incoming }).toEqual({ ...existing, another: 3 })
    applyCreateOpenAITLSSettings(incoming, { enabled: false, profileId: 8 }, true)
    expect({ ...existing, ...incoming }).toEqual({ enable_tls_fingerprint: false, tls_fingerprint_profile_id: 0, unrelated: 'keep', another: 3 })
  })
  it('offers opt-in and profile selection, and warns without changing unavailable settings', async () => {
    const w = mount(OpenAIAdvancedConnectionField, { props: { modelValue: { enabled: false, profileId: 0 }, profiles: [{ id: 8, name: 'Custom' }] } })
    try {
      expect(w.find('[data-testid="openai-tls-profile"]').exists()).toBe(false)
      await w.get('[data-testid="openai-tls-enabled"]').setValue(true)
      expect(w.emitted('update:modelValue')?.[0]).toEqual([{ enabled: true, profileId: 0 }])
      await w.setProps({ modelValue: { enabled: true, profileId: 0 } })
      await w.get('[data-testid="openai-tls-profile"]').setValue('8')
      expect(w.emitted('update:modelValue')?.[1]).toEqual([{ enabled: true, profileId: 8 }])
      await w.setProps({ modelValue: { enabled: true, profileId: 99 } })
      expect(w.get('[data-testid="profile-warning"]').text()).toContain('falls back')
      expect(w.emitted('update:modelValue')).toHaveLength(2)
      await w.get('[data-testid="openai-tls-enabled"]').setValue(false)
      expect(w.emitted('update:modelValue')?.[2]).toEqual([{ enabled: false, profileId: 0 }])
    } finally { w.unmount() }
  })
})
describe('Read-only cache statistics', () => {
  it('computes recorded token ratio and rejects invalid values', () => {
    expect(calculateCacheStatistics(200, 750, 50)?.hitRate).toBe(75)
    expect(calculateCacheStatistics(0, 0, 0)?.hitRate).toBeNull()
    expect(calculateCacheStatistics(100, 0, 0)?.hitRate).toBe(0)
    for (const n of [-1, NaN, Infinity, 1.5, Number.MAX_SAFE_INTEGER+1]) expect(calculateCacheStatistics(n, 0, 0)).toBeNull()
  })
  it('classifies only reported OS, including malformed and empty values', () => {
    expect(reportedClientOS('client (Linux; Android)')).toBe('Android')
    expect(reportedClientOS('client (iPhone; Mac OS X)')).toBe('iOS / iPadOS')
    expect(reportedClientOS('client (Windows NT 10.0)')).toBe('Windows')
    expect(reportedClientOS('Ubuntu Linux')).toBe('Linux')
    expect(reportedClientOS('Darwin')).toBe('macOS')
    expect(reportedClientOS(null)).toBe('Unknown')
    expect(reportedClientOS(42)).toBe('Unknown')
    expect(sevenDayUTCWindow(new Date('2027-01-03T12:00:00Z'))).toEqual({ start_date: '2026-12-28', end_date: '2027-01-03', timezone: 'UTC' })
  })
  it('uses account filters and discards both results on wrong-account logs', async () => {
    vi.mocked(adminUsageAPI.getStats).mockResolvedValue(summary())
    vi.mocked(adminUsageAPI.list).mockResolvedValue(logs(11))
    const w = mount(OpenAICacheDiagnostics, { props: { accountId: 11 } })
    try {
      await w.get('[data-testid="load-cache-statistics"]').trigger('click'); await flushPromises()
      expect(adminUsageAPI.getStats).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 11, nocache: 1, timezone: 'UTC' }))
      expect(adminUsageAPI.list).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 11, page_size: 1 }), expect.objectContaining({ signal: expect.anything() }))
      expect(w.get('[data-testid="cache-hit-rate"]').text()).toBe('75.00%')
      await w.setProps({ accountId: 12 })
      expect(w.find('[data-testid="cache-hit-rate"]').exists()).toBe(false)
      await w.get('[data-testid="load-cache-statistics"]').trigger('click'); await flushPromises()
      expect(w.find('[data-testid="cache-hit-rate"]').exists()).toBe(false)
      expect(w.find('[data-testid="statistics-error"]').exists()).toBe(true)
      expect(w.get('[data-testid="reported-client-os"]').text()).toBe('Unavailable')
    } finally { w.unmount() }
  })
  it.each([false, true])('ignores a previous account response (reject=%s)', async (reject) => {
    const first = deferred<Awaited<ReturnType<typeof adminUsageAPI.getStats>>>()
    const firstLogs = deferred<Awaited<ReturnType<typeof adminUsageAPI.list>>>()
    vi.mocked(adminUsageAPI.getStats).mockReturnValueOnce(first.promise).mockResolvedValueOnce(summary(90, 10, 0))
    vi.mocked(adminUsageAPI.list).mockReturnValueOnce(firstLogs.promise).mockResolvedValueOnce(logs(12, 'Windows'))
    const w = mount(OpenAICacheDiagnostics, { props: { accountId: 11 } })
    try {
      await w.get('[data-testid="load-cache-statistics"]').trigger('click')
      const oldSignal = vi.mocked(adminUsageAPI.list).mock.calls[0]?.[1]?.signal
      await w.setProps({ accountId: 12 })
      expect(oldSignal?.aborted).toBe(true)
      await w.get('[data-testid="load-cache-statistics"]').trigger('click'); await flushPromises()
      expect(w.get('[data-testid="cache-hit-rate"]').text()).toBe('10.00%')
      if (reject) first.reject(new Error('old request failed')); else first.resolve(summary())
      firstLogs.resolve(logs(11)); await flushPromises()
      expect(w.get('[data-testid="cache-hit-rate"]').text()).toBe('10.00%')
      expect(w.get('[data-testid="reported-client-os"]').text()).toBe('Windows')
      expect(w.find('[data-testid="statistics-error"]').exists()).toBe(false)
    } finally { w.unmount() }
  })
  it('does not request statistics for invalid account IDs', async () => {
    const w = mount(OpenAICacheDiagnostics, { props: { accountId: 0 } })
    try { await w.get('[data-testid="load-cache-statistics"]').trigger('click'); expect(adminUsageAPI.getStats).not.toHaveBeenCalled(); expect(adminUsageAPI.list).not.toHaveBeenCalled() } finally { w.unmount() }
  })
})
