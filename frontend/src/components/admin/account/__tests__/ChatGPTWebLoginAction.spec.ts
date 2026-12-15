import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ChatGPTWebLoginAction from '../ChatGPTWebLoginAction.vue'
import { browserLoginHref, defaultBrowserSelection, readBrowserSelection } from '../chatgptBrowserProfile'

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

const testId = (name: string) => '[data-testid="' + name + '"]'

describe('ChatGPT Web local login preparation', () => {
  beforeEach(() => localStorage.clear())

  it('opens only the actual ChatGPT origin by default without opener access or referrer', () => {
    const wrapper = mountAction()
    const link = wrapper.get(testId('chatgpt-web-local-login'))
    expect(link.attributes('href')).toBe('https://chatgpt.com/')
    expect(link.attributes('target')).toBe('_blank')
    expect(link.attributes('rel')).toBe('noopener noreferrer')
    expect(link.attributes('title')).toContain('notConnected')
  })

  it('selects and remembers a real local browser with a named profile', async () => {
    const wrapper = mountAction()
    const settings = wrapper.get(testId('chatgpt-web-profile-settings'))
    await settings.trigger('click')
    expect(wrapper.emitted('update:showProfileSettings')).toEqual([[true]])
    await wrapper.setProps({ showProfileSettings: true })
    expect(settings.attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('[role="status"]').text()).toContain('notConnected')

    await wrapper.get(testId('chatgpt-web-profile-mode')).setValue('dedicated')
    await wrapper.get(testId('chatgpt-web-browser-select')).setValue('chromium')
    await wrapper.get(testId('chatgpt-web-profile-name')).setValue('work_1')
    await wrapper.get(testId('chatgpt-web-profile-save')).trigger('click')
    const href = 'sub2api-chatgpt://open?browser=chromium&profile=work_1'
    expect(wrapper.get(testId('chatgpt-web-local-login')).attributes('href')).toBe(href)
    expect(mountAction().get(testId('chatgpt-web-local-login')).attributes('href')).toBe(href)
    expect(wrapper.emitted('update:showProfileSettings')).toEqual([[true], [false]])
  })

  it('rejects invalid profile names and supports returning to the current browser', async () => {
    const wrapper = mountAction(true)
    await wrapper.get(testId('chatgpt-web-profile-mode')).setValue('dedicated')
    await wrapper.get(testId('chatgpt-web-profile-name')).setValue('../escape')
    expect(wrapper.get(testId('chatgpt-web-profile-save')).attributes('disabled')).toBeDefined()
    expect(wrapper.get(testId('chatgpt-web-local-login')).attributes('href')).toBe('https://chatgpt.com/')
    await wrapper.get(testId('chatgpt-web-profile-mode')).setValue('current')
    await wrapper.get(testId('chatgpt-web-profile-save')).trigger('click')
    expect(readBrowserSelection()).toEqual(defaultBrowserSelection())
  })

  it('fails closed for manipulated local preferences', () => {
    localStorage.setItem('sub2api.chatgpt.local-browser-preference.v1',
      JSON.stringify({ mode: 'dedicated', browser: 'chrome', profile: '../../outside' }))
    expect(readBrowserSelection()).toEqual(defaultBrowserSelection())
    expect(browserLoginHref({ mode: 'dedicated', browser: 'edge', profile: 'x&url=https://example.com' }))
      .toBe('https://chatgpt.com/')
  })
})
