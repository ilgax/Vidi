// @vitest-environment jsdom
import {beforeEach, describe, expect, it, vi} from 'vitest'
import {acquireMediaAsset, MEDIA_ASSET_CONTEXT_EVENT} from './mediaAssets'
import {flushPromises, mount} from '@vue/test-utils'
import MediaActivityImage from './components/MediaActivityImage.vue'

const api = vi.hoisted(() => ({get: vi.fn()}))
vi.mock('./api', () => ({default: api}))
const artwork = 'a'.repeat(64)
const icon = 'b'.repeat(64)
const response = (type = 'image/jpeg', size = 10) => ({status: 200, data: new Blob([new Uint8Array(size)], {type})})

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  localStorage.setItem('token', 'teacher-token')
  URL.createObjectURL = vi.fn().mockReturnValue('blob:thumbnail')
  URL.revokeObjectURL = vi.fn()
  api.get.mockResolvedValue(response())
})

describe('media asset ownership', () => {
  it('shares one authenticated request and object URL until the last release', async () => {
    const first = acquireMediaAsset('device', artwork)
    const second = acquireMediaAsset('device', artwork)
    expect(await first.url).toBe(await second.url)
    expect(api.get).toHaveBeenCalledExactlyOnceWith(`/teacher/media-assets/device/${artwork}`, {responseType: 'blob', timeout: 20_000})
    expect(URL.createObjectURL).toHaveBeenCalledTimes(1)
    first.release()
    first.release()
    expect(URL.revokeObjectURL).not.toHaveBeenCalled()
    second.release()
    expect(URL.revokeObjectURL).toHaveBeenCalledExactlyOnceWith('blob:thumbnail')
  })

  it.each(['image/gif', 'text/html', 'image/svg+xml', ''])('rejects unsupported type %s', async type => {
    api.get.mockResolvedValue(response(type))
    const asset = acquireMediaAsset('device', artwork)
    expect(await asset.url).toBeNull()
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    asset.release()
  })

  it.each([0, 262145])('rejects size %s', async size => {
    api.get.mockResolvedValue(response('image/png', size))
    const asset = acquireMediaAsset('device', artwork)
    expect(await asset.url).toBeNull()
    asset.release()
  })

  it('scopes sharing by device, account and impersonation', async () => {
    const first = acquireMediaAsset('device', artwork)
    await first.url
    const otherDevice = acquireMediaAsset('other-device', artwork)
    await otherDevice.url
    localStorage.setItem('impersonate_id', 'teacher-b')
    const impersonated = acquireMediaAsset('device', artwork)
    await impersonated.url
    localStorage.setItem('token', 'another-account')
    const otherAccount = acquireMediaAsset('device', artwork)
    await otherAccount.url
    expect(api.get).toHaveBeenCalledTimes(4)
    for (const asset of [first, otherDevice, impersonated, otherAccount]) asset.release()
    expect(URL.revokeObjectURL).toHaveBeenCalledTimes(4)
  })

  it('does not create URLs for released or stale-context requests', async () => {
    let resolve!: (value: ReturnType<typeof response>) => void
    api.get.mockImplementation(() => new Promise(r => { resolve = r }))
    const released = acquireMediaAsset('device', artwork)
    released.release()
    resolve(response())
    expect(await released.url).toBeNull()
    const stale = acquireMediaAsset('device', artwork)
    localStorage.setItem('impersonate_id', 'changed')
    resolve(response())
    expect(await stale.url).toBeNull()
    stale.release()
    expect(URL.createObjectURL).not.toHaveBeenCalled()
  })
})

describe('media image fallback chain', () => {
  it('displays decorative artwork with fixed layout dimensions', async () => {
    const wrapper = mount(MediaActivityImage, {props: {deviceId: 'device', artworkSha256: artwork, appIconSha256: icon}})
    await flushPromises()
    expect(wrapper.classes()).toContain('h-12')
    expect(wrapper.get('img').attributes('alt')).toBe('')
    expect(wrapper.get('img').classes()).toContain('object-cover')
    expect(api.get).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    expect(URL.revokeObjectURL).toHaveBeenCalledTimes(1)
  })

  it('uses the app icon after artwork request failure, then generic after decode failure', async () => {
    api.get.mockRejectedValueOnce(new Error('not arrived'))
    const wrapper = mount(MediaActivityImage, {props: {deviceId: 'device', artworkSha256: artwork, appIconSha256: icon}})
    await flushPromises()
    expect(wrapper.get('img').classes()).toContain('object-contain')
    expect(api.get).toHaveBeenLastCalledWith(`/teacher/media-assets/device/${icon}`, expect.anything())
    await wrapper.get('img').trigger('error')
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.find('svg').exists()).toBe(true)
    wrapper.unmount()
  })

  it('uses generic when both requests fail or references are absent', async () => {
    api.get.mockRejectedValue(new Error('missing'))
    const wrapper = mount(MediaActivityImage, {props: {deviceId: 'device', artworkSha256: artwork, appIconSha256: icon}})
    await flushPromises()
    expect(wrapper.find('svg').exists()).toBe(true)
    expect(api.get).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    const oldRecord = mount(MediaActivityImage)
    expect(oldRecord.find('svg').exists()).toBe(true)
    oldRecord.unmount()
  })

  it('loads app icons alone for a small summary image and resets on context change', async () => {
    const wrapper = mount(MediaActivityImage, {props: {deviceId: 'device', appIconSha256: icon, small: true}})
    await flushPromises()
    expect(wrapper.classes()).toContain('h-5')
    expect(wrapper.get('img').classes()).toContain('object-contain')
    localStorage.setItem('impersonate_id', 'another-teacher')
    window.dispatchEvent(new Event(MEDIA_ASSET_CONTEXT_EVENT))
    await flushPromises()
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(URL.revokeObjectURL).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
})
