import { mount, flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Account } from '@/types'
import BrowserAgentPairingModal from '../BrowserAgentPairingModal.vue'

const { getStatus, probe, showError } = vi.hoisted(() => ({ getStatus: vi.fn(), probe: vi.fn(), showError: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key:string) => key }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { getBrowserAgentStatus: getStatus, probeBrowserAgentDotUI: probe } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess: vi.fn() }) }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { props: ['show'], template: '<section v-if="show"><slot/><slot name="footer"/></section>' } }))

const status = { account_id:42, agent_id:'a', profile_id:'work', status:'active', online:true, dot_ui_probe_enabled:true }
const ready = { dot_id:'owner~dot', page_ready:true, composer_available:true, draft_present:false, room_verified:false, delivery_verified:false }
const key = (part:string) => 'admin.accounts.chatgptBrowserAgent.' + part
const start = async () => {
  getStatus.mockResolvedValue({ connected:true, agent:status })
  const wrapper = mount(BrowserAgentPairingModal, { props:{ show:true, account:{ id:42, name:'Synthetic account' } as Account } })
  await flushPromises()
  await wrapper.get('input[placeholder="owner~dot"]').setValue('owner~dot')
  const button = (part:string) => wrapper.findAll('button').find(b => b.text() === key(part))!
  return { wrapper, button }
}

describe('Browser Agent Dot probe UI', () => {
  beforeEach(() => { getStatus.mockReset(); probe.mockReset(); showError.mockReset() })
  it('discards pending and previous evidence when the capability is disabled, then reenabled', async () => {
    const {wrapper, button} = await start()
    try {
      let resolve!: (p:unknown)=>void
      probe.mockImplementationOnce(() => new Promise(r=>{resolve=r}))
      await button('dotProbeAction').trigger('click')
      expect(probe).toHaveBeenCalledWith(42,'owner~dot')
      getStatus.mockResolvedValueOnce({ connected:true, agent:{...status,dot_ui_probe_enabled:false} })
      await button('refresh').trigger('click')
      await flushPromises()
      expect(wrapper.find('input[placeholder="owner~dot"]').exists()).toBe(false)
      resolve(ready);await flushPromises()
      getStatus.mockResolvedValueOnce({connected:true,agent:status})
      await button('refresh').trigger('click')
      await flushPromises()
      expect(wrapper.find('input[placeholder="owner~dot"]').exists()).toBe(true)
      expect(wrapper.text()).not.toContain(key('dotProbeReady'))
      probe.mockResolvedValueOnce(ready)
      await button('dotProbeAction').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain(key('dotProbeUnverified'))
    } finally { wrapper.unmount() }
  })
  it('does not show malformed evidence as a successful inspection', async () => {
    const {wrapper,button}=await start()
    try{
      probe.mockResolvedValueOnce({...ready,draft_present:'false'})
      await button('dotProbeAction').trigger('click')
      await flushPromises()
      expect(showError).toHaveBeenCalledWith(key('dotProbeInvalid'))
      expect(wrapper.text()).not.toContain(key('dotProbeReady'))
    }finally{wrapper.unmount()}
  })
})
