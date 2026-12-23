import type { ChatGPTBrowserAgentStatus, DotUIProbeResult } from '@/api/admin/accounts'

// A successful probe is evidence only for the selected, active pairing.
// A disabled capability or changed identity/pairing invalidates old evidence.
export function dotProbeScope(status: ChatGPTBrowserAgentStatus | null): string | null {
  if (!status || status.online !== true || status.status !== 'active' ||
      status.dot_ui_probe_enabled !== true || !status.agent_id || !status.profile_id ||
      !Number.isSafeInteger(status.account_id) || status.account_id <= 0) return null
  return JSON.stringify([status.account_id, status.agent_id, status.profile_id, status.state_changed_at ?? ''])
}

export function validDotPageID(id: string): boolean {
  return /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.exec(id)?.[0] === id
}

export function validDotProbeResult(result: unknown, target: string): result is DotUIProbeResult {
  if (!result || typeof result !== 'object' || Array.isArray(result)) return false
  const p = result as Record<string, unknown>
  return Object.keys(p).length === 6 && p.dot_id === target &&
    p.page_ready === true && p.composer_available === true && typeof p.draft_present === 'boolean' &&
    p.room_verified === false && p.delivery_verified === false
}
