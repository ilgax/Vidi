// @vitest-environment jsdom
import {afterEach, describe, expect, it, vi} from 'vitest'
import {flushPromises, mount} from '@vue/test-utils'
import DomainIcon from './DomainIcon.vue'
const acquire = vi.hoisted(() => vi.fn())
vi.mock('../domainIcons', () => ({acquireDomainIcon: acquire}))
afterEach(() => vi.resetAllMocks())
describe('dynamic domain icons', () => {
  it('loads arbitrary domains and falls back on image errors', async () => {
    const release = vi.fn()
    acquire.mockReturnValue({url: Promise.resolve('blob:discovered-icon'), release})
    const wrapper = mount(DomainIcon, {props: {domain: 'never-listed.example'}})
    await flushPromises()
    expect(acquire).toHaveBeenCalledWith('never-listed.example')
    expect(wrapper.get('img').attributes('src')).toBe('blob:discovered-icon')
    await wrapper.get('img').trigger('error')
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.find('svg').exists()).toBe(true)
    wrapper.unmount()
    expect(release).toHaveBeenCalledOnce()
  })
  it('ignores stale responses after domain changes and releases requests', async () => {
    let resolve!: (value: string) => void
    const releases = [vi.fn(), vi.fn()]
    acquire.mockReturnValueOnce({url: new Promise<string>(done => { resolve = done }), release: releases[0]})
      .mockReturnValueOnce({url: Promise.resolve(null), release: releases[1]})
    const wrapper = mount(DomainIcon, {props: {domain: 'first.example'}})
    await wrapper.setProps({domain: 'second.example'})
    resolve('blob:old-icon')
    await flushPromises()
    expect(wrapper.find('img').exists()).toBe(false)
    expect(releases[0]).toHaveBeenCalledOnce()
    wrapper.unmount()
    expect(releases[1]).toHaveBeenCalledOnce()
  })
})
