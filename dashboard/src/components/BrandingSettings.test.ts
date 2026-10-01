// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import BrandingSettings from './BrandingSettings.vue'
import en from '../i18n/locales/en.json'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('../composables/useToast', () => ({ useToast: () => ({ add: vi.fn() }) }))

const LOCK = 'https://res.cloudinary.com/demo/image/upload/vidi/branding/lock.png'
const BLOCK = 'https://res.cloudinary.com/demo/image/upload/vidi/branding/block.png'

async function setup() {
  const wrapper = mount(BrandingSettings, {
    global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })] },
  })
  await flushPromises()
  return wrapper
}

describe('teacher branding settings', () => {
  beforeEach(() => vi.resetAllMocks())

  it('shows the app defaults until the teacher uploads images', async () => {
    api.get.mockResolvedValue({ data: { data: { home_image_url: null, lock_image_url: null, app_block_image_url: null } } })
    const wrapper = await setup()

    expect(api.get).toHaveBeenCalledWith('/teacher/branding')
    expect(wrapper.text()).toContain('Home screen image')
    expect(wrapper.text()).toContain('Default lock image')
    expect(wrapper.text()).toContain('App block image')
    expect(wrapper.findAll('img')).toHaveLength(0)
    expect(wrapper.text()).not.toContain('Use default')
  })

  it('uploads each image to its own branding slot', async () => {
    api.get.mockResolvedValue({ data: { data: { home_image_url: null, lock_image_url: null, app_block_image_url: null } } })
    api.post.mockResolvedValue({ data: { data: { home_image_url: null, lock_image_url: null, app_block_image_url: BLOCK } } })
    const wrapper = await setup()

    const input = wrapper.findAll('input[type="file"]')[2]
    const file = new File(['png'], 'block.png', { type: 'image/png' })
    Object.defineProperty(input.element, 'files', { value: [file] })
    await input.trigger('change')
    await flushPromises()

    expect(api.post).toHaveBeenCalledWith('/teacher/branding/app-block-image', expect.any(FormData))
    expect(wrapper.find('img').attributes('src')).toBe(BLOCK)
  })

  it('restores the app default for one image only', async () => {
    api.get.mockResolvedValue({ data: { data: { home_image_url: null, lock_image_url: LOCK, app_block_image_url: BLOCK } } })
    api.delete.mockResolvedValue({ data: { data: { home_image_url: null, lock_image_url: null, app_block_image_url: BLOCK } } })
    const wrapper = await setup()

    const reset = wrapper.findAll('button').filter(b => b.text() === 'Use default')
    expect(reset).toHaveLength(2)
    await reset[0].trigger('click')
    await flushPromises()

    expect(api.delete).toHaveBeenCalledWith('/teacher/branding/lock-image')
    expect(wrapper.findAll('img').map(i => i.attributes('src'))).toEqual([BLOCK])
  })
})
