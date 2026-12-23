import { describe, expect, it } from 'vitest'
import type { ChatGPTBrowserAgentStatus } from '@/api/admin/accounts'
import { dotProbeScope, validDotPageID, validDotProbeResult } from '../dotProbeState'

const active: ChatGPTBrowserAgentStatus = { account_id: 42, agent_id: 'a', profile_id: 'work', status: 'active', online: true, dot_ui_probe_enabled: true, state_changed_at: 'before' }
describe('Dot probe evidence scope', () => {
  it('invalidates old evidence on capability disable, pairing or lifecycle change', () => {
    const initial = dotProbeScope(active)
    expect(initial).not.toBeNull()
    expect(dotProbeScope({ ...active, dot_ui_probe_enabled: false })).toBeNull()
    expect(dotProbeScope({ ...active, online: false })).toBeNull()
    expect(dotProbeScope({ ...active, status: 'revoked' })).toBeNull()
    expect(dotProbeScope({ ...active, agent_id: 'b' })).not.toBe(initial)
    expect(dotProbeScope({ ...active, account_id: 43 })).not.toBe(initial)
    expect(dotProbeScope({ ...active, state_changed_at: 'after' })).not.toBe(initial)
    expect(dotProbeScope({ ...active, profile_id: 'other' })).not.toBe(initial)
  })
  it('requires an exact ID and exact redacted response, not merely truthiness', () => {
    expect(validDotPageID('owner~dot')).toBe(true)
    expect(validDotPageID('owner~dot\n')).toBe(false)
    const good = { dot_id: 'owner~dot', page_ready: true, composer_available: true, draft_present: false, room_verified: false, delivery_verified: false }
    expect(validDotProbeResult(good, 'owner~dot')).toBe(true)
    expect(validDotProbeResult({ ...good, draft_present: 'false' }, 'owner~dot')).toBe(false)
    expect(validDotProbeResult({ ...good, page_ready: 1 }, 'owner~dot')).toBe(false)
    expect(validDotProbeResult({ ...good, delivery_verified: true }, 'owner~dot')).toBe(false)
    expect(validDotProbeResult({ ...good, room_id: 'private' }, 'owner~dot')).toBe(false)
    expect(validDotProbeResult(good, 'another~dot')).toBe(false)
  })
})
