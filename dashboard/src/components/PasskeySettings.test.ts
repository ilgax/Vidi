// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import PasskeySettings from './PasskeySettings.vue'
import en from '../i18n/locales/en.json'

const auth = vi.hoisted(() => ({
  listPasskeys: vi.fn(), registerPasskey: vi.fn(), renamePasskey: vi.fn(), deletePasskey: vi.fn(),
}))
vi.mock('../stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('../composables/useToast', () => ({ useToast: () => ({ add: vi.fn() }) }))

const entries = [
  { id: 'a', name: 'Work laptop', created_at: '2026-08-21T10:00:00Z', last_used_at: '2026-09-08T10:00:00Z', transports: ['internal'], device_type: 'single_device' },
  { id: 'b', name: 'Security key', created_at: '2026-08-22T10:00:00Z', last_used_at: null, transports: ['usb'], device_type: 'single_device' },
]

afterEach(() => vi.unstubAllEnvs())

async function setup() {
  const wrapper = mount(PasskeySettings, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
      stubs: { UiDialog: { template: '<div role="dialog"><slot /></div>' }, OverflowMenu: true },
    },
  })
  await flushPromises()
  return wrapper
}

describe('passkey management', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    auth.listPasskeys.mockResolvedValue(entries)
  })

  it('shows each name and last-used/added date and keeps Add available', async () => {
    const wrapper = await setup()
    expect(wrapper.text()).toContain('Work laptop')
    expect(wrapper.text()).toContain('Security key')
    expect(wrapper.text()).toContain('Last used Sep 8, 2026')
    expect(wrapper.text()).toContain('Added Aug 22, 2026')
    expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
    await wrapper.get('button').trigger('click')
    await wrapper.get('#passkey-name').setValue('My phone')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(auth.registerPasskey).toHaveBeenCalledWith('My phone')
    expect(auth.listPasskeys).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  })

  it('allows a default name and reports duplicate registration without closing', async () => {
    auth.registerPasskey.mockRejectedValue({ response: { data: { detail: 'Passkey is already registered' } } })
    const wrapper = await setup()
    await wrapper.get('button').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(auth.registerPasskey).toHaveBeenCalledWith(undefined)
    expect(wrapper.get('[role="alert"]').text()).toContain('already registered')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
  })

  it('renames only the selected key and reloads the list', async () => {
    const wrapper = await setup()
    wrapper.findAllComponents({ name: 'OverflowMenu' })[1]!.vm.$emit('select', 'rename')
    await flushPromises()
    expect((wrapper.get('#passkey-name').element as HTMLInputElement).value).toBe('Security key')
    await wrapper.get('#passkey-name').setValue('YubiKey')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(auth.renamePasskey).toHaveBeenCalledWith('b', 'YubiKey')
    expect(auth.deletePasskey).not.toHaveBeenCalled()
    expect(auth.listPasskeys).toHaveBeenCalledTimes(2)
  })

  it('confirms removal, requires a password, removes only the selected ID, and keeps its sibling', async () => {
    const wrapper = await setup()
    wrapper.findAllComponents({ name: 'OverflowMenu' })[0]!.vm.$emit('select', 'remove')
    await flushPromises()
    expect(auth.deletePasskey).not.toHaveBeenCalled()
    expect(wrapper.get('[role="dialog"]').text()).toContain('Remove “Work laptop”?')
    expect(wrapper.get('[type="submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('#passkey-password').setValue('current-password')
    auth.listPasskeys.mockResolvedValue([entries[1]])
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(auth.deletePasskey).toHaveBeenCalledWith('a', 'current-password')
    expect(wrapper.text()).not.toContain('Work laptop')
    expect(wrapper.text()).toContain('Security key')
  })

  it('leaves keys intact and clears password after failed verification', async () => {
    auth.deletePasskey.mockRejectedValue({ response: { data: { detail: 'Current password is incorrect' } } })
    const wrapper = await setup()
    wrapper.findAllComponents({ name: 'OverflowMenu' })[0]!.vm.$emit('select', 'remove')
    await flushPromises()
    await wrapper.get('#passkey-password').setValue('wrong-password')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('incorrect')
    expect((wrapper.get('#passkey-password').element as HTMLInputElement).value).toBe('')
    expect(auth.listPasskeys).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Work laptop')
    expect(wrapper.text()).toContain('Security key')
  })

  it('does not remove anything when the confirmation is cancelled', async () => {
    const wrapper = await setup()
    wrapper.findAllComponents({ name: 'OverflowMenu' })[0]!.vm.$emit('select', 'remove')
    await flushPromises()
    await wrapper.get('[role="dialog"] button[type="button"]').trigger('click')
    expect(auth.deletePasskey).not.toHaveBeenCalled()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  })

  it('disables adding at the limit', async () => {
    auth.listPasskeys.mockResolvedValue(Array.from({ length: 10 }, (_, i) => ({ ...entries[0], id: String(i) })))
    const wrapper = await setup()
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('up to 10 passkeys')
  })

  it('shows load errors instead of claiming no keys and supports retry', async () => {
    auth.listPasskeys.mockRejectedValueOnce(new Error('offline'))
    const wrapper = await setup()
    expect(wrapper.get('[role="alert"]').text()).toContain('Could not load')
    expect(wrapper.text()).not.toContain('No passkey registered')
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
    await wrapper.findAll('button').at(-1)!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Work laptop')
  })
})

describe('passkey domain binding', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    auth.listPasskeys.mockResolvedValue(entries)
  })

  it('shows the configured domain and keeps registration available on the RP origin', async () => {
    // jsdom serves this suite from http://localhost:3000.
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'http://localhost:3000')
    const wrapper = await setup()

    expect(wrapper.get('#passkey-domain').text()).toBe('localhost')
    expect(wrapper.text()).toContain('These passkeys are bound to localhost.')
    expect(wrapper.get('button').attributes('disabled')).toBeUndefined()
  })

  it('does not offer a registration ceremony from another frontend hostname', async () => {
    vi.stubEnv('VITE_PASSKEY_ORIGIN', 'https://panel.example.com')
    const wrapper = await setup()

    expect(wrapper.get('#passkey-domain').text()).toBe('panel.example.com')
    expect(wrapper.text()).toContain('Passkeys can only be added on panel.example.com')
    expect(wrapper.get('a[href="https://panel.example.com/account"]').text()).toContain(
      'Manage passkeys on panel.example.com',
    )
    expect(wrapper.find('button').exists()).toBe(false)

    // Listing, renaming, and removal do not require a WebAuthn ceremony.
    expect(wrapper.text()).toContain('Work laptop')
    wrapper.findAllComponents({ name: 'OverflowMenu' })[0]!.vm.$emit('select', 'rename')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
  })
})
