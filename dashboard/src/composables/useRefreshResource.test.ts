// @vitest-environment jsdom
import {afterEach, beforeEach, expect, it, vi} from 'vitest'
import {defineComponent, h} from 'vue'
import {flushPromises, mount} from '@vue/test-utils'
import {invalidateRefreshScope, useRefreshResource} from './useRefreshResource'
const key = {actor: 'teacher-a', effective: 'self', ownership: 1, resource: 'fixture'}
const wrappers: ReturnType<typeof mount>[] = []
function render(read: (signal: AbortSignal) => Promise<number>) {
  let resource!: ReturnType<typeof useRefreshResource<number>>
  wrappers.push(mount(defineComponent({setup() {
    resource = useRefreshResource(key, {read, pending: value => value > 0})
    return () => h('p', `${resource.snapshot.value}:${resource.observing.value}:${resource.stale.value}`)
  }})))
  return resource
}
function visibility(hidden: boolean) {
  Object.defineProperty(document, 'hidden', {value: hidden, configurable: true})
  document.dispatchEvent(new Event('visibilitychange'))
}
beforeEach(() => { vi.useFakeTimers(); visibility(false) })
afterEach(() => { wrappers.splice(0).forEach(w => w.unmount()); invalidateRefreshScope(); vi.useRealTimers() })
it('shares one read and one trailing refresh across mounted consumers', async () => {
  let resolve!: (n: number) => void
  const read = vi.fn(() => new Promise<number>(r => { resolve = r }))
  const a = render(read), b = render(read)
  await vi.advanceTimersByTimeAsync(300)
  expect(read).toHaveBeenCalledTimes(1)
  for (let i = 0; i < 100; i++) { a.refresh(); b.refresh() }
  resolve(0); await flushPromises(); await vi.advanceTimersByTimeAsync(300)
  expect(read).toHaveBeenCalledTimes(2)
  wrappers[0]!.unmount(); resolve(2); await flushPromises()
  expect(b.snapshot.value).toBe(2)
})
it('defers hidden startup and reconciles once after a visible transition', async () => {
  visibility(true)
  const read = vi.fn(async () => 0)
  const resource = render(read)
  resource.refresh(); await vi.advanceTimersByTimeAsync(60000)
  expect(read).not.toHaveBeenCalled()
  visibility(false); resource.refresh(); await vi.advanceTimersByTimeAsync(300)
  expect(read).toHaveBeenCalledTimes(1)
  visibility(true); resource.refresh(); visibility(false); resource.refresh()
  await vi.advanceTimersByTimeAsync(300)
  expect(read).toHaveBeenCalledTimes(2)
})
it('expires at 60 seconds independently of a permanently unresolved read', async () => {
  const read = vi.fn(() => new Promise<number>(() => {}))
  const resource = render(read)
  resource.observe(60000)
  await vi.advanceTimersByTimeAsync(60000)
  expect(resource.observing.value).toBe(false)
  expect(read).toHaveBeenCalledTimes(1)
})
it('uses monotonic expiry through wall-clock jumps and ignores disposed responses', async () => {
  let resolve!: (n: number) => void
  const read = vi.fn(() => new Promise<number>(r => { resolve = r }))
  const resource = render(read); resource.observe(60000)
  await vi.advanceTimersByTimeAsync(300)
  vi.setSystemTime(new Date('2040-01-01')); expect(resource.observing.value).toBe(true)
  wrappers[0]!.unmount(); expect(read.mock.calls[0]?.length).toBe(1)
  resolve(9); await flushPromises()
  expect(resource.snapshot.value).toBe(null)
  expect(vi.getTimerCount()).toBe(0)
})
it('retains a successful snapshot on malformed/error reads and stops on authorization failure', async () => {
  const read = vi.fn< (signal: AbortSignal) => Promise<number> >().mockResolvedValueOnce(3).mockRejectedValueOnce(new Error('malformed')).mockRejectedValueOnce({response: {status: 403}})
  const resource = render(read)
  await vi.advanceTimersByTimeAsync(300); resource.refresh()
  await vi.advanceTimersByTimeAsync(300)
  expect(resource.snapshot.value).toBe(3); expect(resource.stale.value).toBe(true)
  await vi.advanceTimersByTimeAsync(5000)
  expect(resource.snapshot.value).toBe(null); expect(resource.observing.value).toBe(false)
  resource.refresh(); await vi.advanceTimersByTimeAsync(30000)
  expect(read).toHaveBeenCalledTimes(3)
})

it('observes a newly accepted identity but does not restart the expired original operation', async () => {
  let ids = ['first']
  let resource!: ReturnType<typeof useRefreshResource<string[]>>
  const read = vi.fn(async () => ids)
  wrappers.push(mount(defineComponent({setup() {
    resource = useRefreshResource(key, {read, pending: page => page.length > 0, observationIDs: page => page, passiveMs: 30000})
    return () => h('p', String(resource.observing.value))
  }})))
  await vi.advanceTimersByTimeAsync(60300)
  expect(resource.observing.value).toBe(false)
  resource.refresh(); await vi.advanceTimersByTimeAsync(300)
  expect(resource.observing.value).toBe(false)
  ids = ['first', 'second']; resource.refresh(); await vi.advanceTimersByTimeAsync(300)
  expect(resource.observing.value).toBe(true)
  const before = read.mock.calls.length
  await vi.advanceTimersByTimeAsync(5000)
  expect(read.mock.calls.length).toBe(before + 1)
})
