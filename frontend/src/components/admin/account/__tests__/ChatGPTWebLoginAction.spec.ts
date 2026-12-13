import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ChatGPTWebLoginAction from '../ChatGPTWebLoginAction.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const mountAction = (showProfileSettings = false) => mount(ChatGPTWebLoginAction, {
  props: { showProfileSettings },
  global: {
    stubs: {
      BaseDialog: {
        props: ['show'],
        template: '<section v-if="show"><slot/><slot name="footer"/></section>'
      }
    }
  }
})

describe('ChatGPT Web local login preparation', () => {
  it('opens only the actual ChatGPT origin in the operator browser without opener access or referrer', () => {
    const wrapper = mountAction()
    const link = wrapper.get('[data-testid="chatgpt-web-local-login"]')
    expect(link.attributes('href')).toBe('https://chatgpt.com/')
    expect(link.attributes('target')).toBe('_blank')
    expect(link.attributes('rel')).toBe('noopener noreferrer')
    expect(link.attributes('title')).toContain('notConnected')
  })

  it('opens profile instructions and makes the unconnected state explicit', async () => {
    const wrapper = mountAction()
    const settings = wrapper.get('[data-testid="chatgpt-web-profile-settings"]')
    expect(settings.attributes('aria-expanded')).toBe('false')
    await settings.trigger('click')
    expect(wrapper.emitted('update:showProfileSettings')).toEqual([[true]])
    await wrapper.setProps({ showProfileSettings: true })
    expect(settings.attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('[role="status"]').text()).toContain('notConnected')
    expect(wrapper.text()).toContain('chooseProfile')
    const links = wrapper.findAll('a')
    expect(links).toHaveLength(2)
    for (const link of links) {
      expect(link.attributes('href')).toBe('https://chatgpt.com/')
      expect(link.attributes('rel')).toBe('noopener noreferrer')
    }
    await wrapper.findAll('button').at(-1)!.trigger('click')
    expect(wrapper.emitted('update:showProfileSettings')).toEqual([[true], [false]])
  })
})
