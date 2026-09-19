// @vitest-environment jsdom
// @vitest-environment-options {"url": "https://vidi.example.com/"}
import {afterEach, describe, expect, it, vi} from 'vitest'
import {mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import LoginView from './LoginView.vue'
import en from '../i18n/locales/en.json'

vi.mock('vue-router', () => ({useRouter: () => ({push: vi.fn(), replace: vi.fn()})}))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({
    login: vi.fn(),
    loginWithPasskey: vi.fn(),
    logout: vi.fn(),
    user: null,
    token: null,
  }),
}))

function setup() {
  return mount(LoginView, {
    global: {
      plugins: [
        createI18n({legacy: false, locale: 'en', messages: {en}}),
      ],
    },
  })
}

afterEach(() => {
  vi.unstubAllEnvs()
})

describe('login passkey origin gating', () => {
  it('keeps the passkey button on the configured RP origin', () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'https://vidi.example.com')
    const wrapper = setup()

    expect(wrapper.find('#passkey-login').exists()).toBe(true)
    expect(wrapper.find('#passkey-origin-link').exists()).toBe(false)
  })

  it('links to the configured passkey origin instead of launching an incompatible ceremony', () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'https://panel.example.com')
    const wrapper = setup()

    expect(wrapper.find('#passkey-login').exists()).toBe(false)
    const link = wrapper.get('#passkey-origin-link')
    expect(link.attributes('href')).toBe('https://panel.example.com/login')
    expect(link.text()).toContain('panel.example.com')
    expect(link.text()).toContain('Use passkey on panel.example.com')
    expect(wrapper.text()).toContain('Passkeys are bound to panel.example.com')
  })
})