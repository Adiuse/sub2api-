import { beforeEach, describe, expect, it, vi } from 'vitest'

const { get, post, del } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  del: vi.fn()
}))

vi.mock('@/api/client', () => ({
  apiClient: { get, post, delete: del }
}))

import {
  confirmBrowserAgentIdentity,
  createBrowserAgentPairing,
  getBrowserAgentStatus,
  probeBrowserAgentDotUI,
  revokeBrowserAgent
} from '@/api/admin/accounts'

describe('admin ChatGPT Browser Agent API', () => {
  beforeEach(() => {
    get.mockReset()
    post.mockReset()
    del.mockReset()
  })

  it('creates a single-use pairing for the selected local profile', async () => {
    const settings = { browser: 'chrome' as const, locale: '', timezone: '', user_agent: '', proxy: '' }
    const pairing = {
      pairing_code: 'one-time-code',
      profile_id: 'work_1',
      expires_at: '2026-12-13T12:00:00Z',
      one_time: true
    }
    post.mockResolvedValueOnce({ data: pairing })

    await expect(createBrowserAgentPairing(42, 'work_1', settings)).resolves.toEqual(pairing)
    expect(post).toHaveBeenCalledWith('/admin/accounts/42/browser-agent/pairing', { profile_id: 'work_1', settings })
  })

  it('reads the persisted Browser Agent identity and connection state', async () => {
    const status = { connected: true, agent: { account_id: 42, profile_id: 'work_1', status: 'active', online: true, identity_fingerprint: 'a'.repeat(64) } }
    get.mockResolvedValueOnce({ data: status })

    await expect(getBrowserAgentStatus(42)).resolves.toEqual(status)
    expect(get).toHaveBeenCalledWith('/admin/accounts/42/browser-agent')
  })

  it('uses the existing admin API for an explicit bounded UI probe', async () => {
    const probe = { dot_id: 'owner~dot', page_ready: true, composer_available: true, draft_present: false, room_verified: false, delivery_verified: false }
    post.mockResolvedValueOnce({ data: probe })
    await expect(probeBrowserAgentDotUI(42, 'owner~dot')).resolves.toEqual(probe)
    expect(post).toHaveBeenCalledWith('/admin/accounts/42/browser-agent/dot-ui/probe', { dot_id: 'owner~dot' }, { timeout: 45000 })
  })

  it('requires an explicit identity fingerprint when confirming and supports revocation', async () => {
    post.mockResolvedValueOnce({ data: { confirmed: true } })
    del.mockResolvedValueOnce({ data: undefined })

    await expect(confirmBrowserAgentIdentity(42, 'a'.repeat(64))).resolves.toBeUndefined()
    await expect(revokeBrowserAgent(42)).resolves.toBeUndefined()
    expect(post).toHaveBeenCalledWith('/admin/accounts/42/browser-agent/confirm', { identity_fingerprint: 'a'.repeat(64) })
    expect(del).toHaveBeenCalledWith('/admin/accounts/42/browser-agent')
  })
})
