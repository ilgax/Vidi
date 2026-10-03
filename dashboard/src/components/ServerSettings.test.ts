// @vitest-environment jsdom
import {beforeEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import {createI18n} from 'vue-i18n'
import ServerSettings from './ServerSettings.vue'

const api = vi.hoisted(() => ({get: vi.fn(), put: vi.fn()}))
vi.mock('../api', () => ({default: api}))

const row = (key: string, kind: string, value: unknown, source: string, group = 'media') => ({
  key, group, kind, services: ['admin'], live: true, value, source, env_value: source === 'default' ? null : value, default: value,
})
const response = (rpm: number, source: string) => ({data: {data: {refresh_seconds: 30, settings: [
  row('MEDIA_CATEGORY_MODEL', 'text', 'gemini-3.5-flash-lite', 'env'),
  row('MEDIA_CATEGORY_RPM', 'integer', rpm, source),
  row('IOS_DNS_V2_ENABLED', 'boolean', false, 'default', 'dns'),
]}}})

async function setup() {
  const wrapper = mount(ServerSettings, {global: {plugins: [createI18n({legacy: false, locale: 'en', messages: {en: {}}})]}})
  await flushPromises()
  return wrapper
}

describe('server settings editor', () => {
  beforeEach(() => vi.resetAllMocks())

  it('shows where each value comes from and saves only edits', async () => {
    api.get.mockResolvedValue(response(10, 'env'))
    api.put.mockResolvedValue(response(15, 'dashboard'))
    const wrapper = await setup()

    expect(wrapper.text()).toContain('Gemini requests per minute')
    expect(wrapper.text()).toContain('From .env')
    expect(wrapper.find('button[type="submit"]').attributes('disabled')).toBeDefined()

    await wrapper.find('#server-setting-media_category_rpm').setValue('15')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(api.put).toHaveBeenCalledWith('/dev/server-settings', {changes: {MEDIA_CATEGORY_RPM: 15}}, expect.anything())
    expect(wrapper.text()).toContain('Saved here')
    expect(wrapper.text()).toContain('Use .env value')
  })

  it('removes a saved value to fall back to .env', async () => {
    api.get.mockResolvedValue(response(15, 'dashboard'))
    api.put.mockResolvedValue(response(10, 'env'))
    const wrapper = await setup()

    await wrapper.findAll('button').find(button => button.text() === 'Use .env value')!.trigger('click')
    await flushPromises()

    expect(api.put).toHaveBeenCalledWith('/dev/server-settings', {changes: {MEDIA_CATEGORY_RPM: null}}, expect.anything())
    expect(wrapper.text()).not.toContain('Use .env value')
  })

  it('names the setting a validation error belongs to', async () => {
    api.get.mockResolvedValue(response(10, 'env'))
    api.put.mockRejectedValue({response: {data: {detail: {errors: {MEDIA_CATEGORY_RPM: 'must be between 1 and 1000'}}}}})
    const wrapper = await setup()

    await wrapper.find('#server-setting-media_category_rpm').setValue('0')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toBe('Gemini requests per minute: must be between 1 and 1000')
  })
})
