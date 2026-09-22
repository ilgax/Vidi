// @vitest-environment jsdom
import {afterEach, beforeEach, expect, it, vi} from 'vitest'
import {defineComponent, h} from 'vue'
import {mount, type VueWrapper} from '@vue/test-utils'
import {useDeviceOperations} from './useDeviceOperations'
import {invalidateRefreshScope} from './useRefreshResource'
const fixture = vi.hoisted(() => ({get: vi.fn(), post: vi.fn(), listeners: new Map<string, Set<unknown>>()}))
vi.mock('../api', () => ({default: fixture}))
vi.mock('../stores/ws', () => ({useWsStore: () => ({on(topic: string, fn: unknown) {if (!fixture.listeners.has(topic)) fixture.listeners.set(topic,new Set());fixture.listeners.get(topic)!.add(fn)}, off(topic: string, fn: unknown) {fixture.listeners.get(topic)?.delete(fn)}})}))
let wrappers: VueWrapper[] = []
let resources: ReturnType<typeof useDeviceOperations>[] = []
const start = Date.parse('2026-09-22T12:00:00Z')
let elapsed = 0, expires: number | null = 300_000
function response(terminal = false) {
 const operation = {protocol_version:1,operation_id:'op_00000000000000000000000000000001',kind:'screen_time',device_id:'dvc_fixture',version:terminal?2:1,state:terminal?'verified':'waiting_for_device',terminal,evidence:terminal?'committed_snapshot':'none',accepted_at:new Date(start).toISOString(),updated_at:new Date(start+elapsed).toISOString(),expires_at:expires===null?null:new Date(start+expires).toISOString()}
 return {data:{data:{active:terminal?[]:[operation],items:[operation],next_cursor:''},meta:{server_time:new Date(start+elapsed).toISOString()}}}
}
function render() {
 const Child=defineComponent({setup(){const r=useDeviceOperations('dvc_fixture');resources.push(r);return()=>h('p',`${r.snapshot.value?.operations[0]?.state}:${r.observing.value}:${Boolean(r.error.value)}`)}})
 wrappers.push(mount(defineComponent({setup(){return()=>h('div',[h(Child),h(Child)])}})))
}
async function advance(ms:number) {await vi.advanceTimersByTimeAsync(ms)}
function visibility(hidden:boolean){Object.defineProperty(document,'hidden',{value:hidden,configurable:true});document.dispatchEvent(new Event('visibilitychange'))}
beforeEach(()=>{vi.useFakeTimers();vi.setSystemTime(start);elapsed=0;expires=300_000;visibility(false);fixture.get.mockReset();fixture.post.mockReset();fixture.listeners.clear();resources=[]})
afterEach(()=>{wrappers.splice(0).forEach(w=>w.unmount());invalidateRefreshScope();vi.useRealTimers()})
it.each(['HTTP','malformed'])('recovers a slow-monitor %s failure after fast observation has ended', async failure=>{
 let failed=false
 fixture.get.mockImplementation(async () => {
   elapsed = Date.now() - start
   if (elapsed >= 85_000 && !failed) {
     failed = true
     if (failure === 'HTTP') throw {response: {status: 503}}
     return {data: {data: {active: null}}}
   }
   return response(elapsed >= 120_000)
 })
 render();await advance(80_000);expect(resources[0]!.observing.value).toBe(false)
 await advance(160_000);expect(failed).toBe(true);expect(resources[0]!.snapshot.value?.operations[0]?.terminal).toBe(true);expect(resources[0]!.error.value).toBeNull();expect(resources[0]!.observing.value).toBe(false)
 expect(fixture.post).not.toHaveBeenCalled();const count=fixture.get.mock.calls.length;await advance(120_000);expect(fixture.get).toHaveBeenCalledTimes(count)
 expect(fixture.get.mock.calls.length).toBeLessThan(25)
 wrappers.splice(0).forEach(w=>w.unmount());expect(vi.getTimerCount()).toBe(0);expect([...fixture.listeners.values()].every(s=>s.size===0)).toBe(true)
})
it('bounds repeated slow-monitor failures without passive budget resets',async()=>{
 let failures=0;fixture.get.mockImplementation(async()=>{elapsed=Date.now()-start;if(elapsed>=85_000){failures++;throw Error('offline')}return response()})
 render();await advance(600_000);expect(failures).toBe(5);expect(resources[0]!.stale.value).toBe(true);expect(resources[0]!.snapshot.value?.operations[0]?.terminal).toBe(false);expect(resources[0]!.observing.value).toBe(false);expect(vi.getTimerCount()).toBe(0)
})

it.each(['seconds', 'date'])('respects %s Retry-After after observation, including manual reads', async format => {
  let failedAt: number | undefined
  const calls: number[] = []
  fixture.get.mockImplementation(async () => {
    elapsed = Date.now() - start; calls.push(elapsed)
    if (elapsed >= 85_000 && failedAt === undefined) {
      failedAt = elapsed
      const headers = format === 'seconds' ? {'retry-after': '40'} : {
        'retry-after': new Date(start + elapsed + 40_000).toUTCString(), date: new Date(start + elapsed).toUTCString(),
      }
      throw {response: {status: 503, headers}}
    }
    return response(elapsed >= 120_000)
  })
  render(); await advance(100_000)
  expect(failedAt).toBeDefined()
  const count = calls.length
  await resources[0]!.readNow(true); resources[1]!.refresh()
  await advance(20_000); expect(calls).toHaveLength(count)
  await advance(30_000)
  expect(calls.at(-1)! - failedAt!).toBeGreaterThanOrEqual(40_000)
  expect(resources[0]!.snapshot.value?.operations[0]?.terminal).toBe(true)
  expect(resources[0]!.observing.value).toBe(false)
})
it('reconciles an expiry during recovery without fabricating terminal failure or polling forever', async () => {
  expires = 100_000
  let failures = 0
  fixture.get.mockImplementation(async () => {
    elapsed = Date.now() - start
    if (elapsed >= 85_000 && failures++ < 2) throw Error('offline')
    return response() // The server has not persisted a terminal transition yet.
  })
  render(); await advance(240_000)
  expect(resources[0]!.snapshot.value?.operations[0]?.state).toBe('waiting_for_device')
  expect(resources[0]!.error.value).toBeNull()
  expect(resources[0]!.observing.value).toBe(false)
  expect(vi.getTimerCount()).toBe(0)
})
it('keeps healthy persistent work monitored but bounds its read-error recovery', async () => {
  expires = null
  let fail = false
  fixture.get.mockImplementation(async () => {elapsed = Date.now() - start; if (fail) throw Error('offline'); return response()})
  render(); await advance(360_000)
  expect(resources[0]!.snapshot.value?.operations[0]?.expires_at).toBeNull()
  const healthy = fixture.get.mock.calls.length
  await advance(60_000); expect(fixture.get.mock.calls.length).toBeGreaterThan(healthy)
  fail = true
  const before = fixture.get.mock.calls.length
  await advance(240_000)
  expect(fixture.get.mock.calls.length - before).toBe(5)
  expect(vi.getTimerCount()).toBe(0)
})
it('defers hidden startup and recovery, coalesces resume, and never restarts fast observation', async () => {
  visibility(true)
  let fail = false
  fixture.get.mockImplementation(async () => {elapsed = Date.now() - start; if (fail) throw Error('offline'); return response(elapsed >= 240_000)})
  render(); await advance(60_000); expect(fixture.get).not.toHaveBeenCalled()
  visibility(false); await advance(80_000)
  expect(resources[0]!.observing.value).toBe(false)
  fail = true; resources[0]!.refresh(); await advance(1000)
  expect(resources[0]!.error.value).not.toBeNull()
  visibility(true); const count = fixture.get.mock.calls.length
  await advance(120_000); expect(fixture.get).toHaveBeenCalledTimes(count)
  fail = false; visibility(false); resources[1]!.refresh(); await advance(1000)
  expect(fixture.get).toHaveBeenCalledTimes(count + 1)
  expect(resources[0]!.snapshot.value?.operations[0]?.terminal).toBe(true)
  expect(resources[0]!.observing.value).toBe(false)
  expect(fixture.post).not.toHaveBeenCalled()
})
it.each([401, 403, 404])('cancels slow monitoring on authorization status %s', async status => {
  fixture.get.mockImplementation(async () => {elapsed = Date.now() - start; if (elapsed >= 85_000) throw {response: {status}}; return response()})
  render(); await advance(120_000)
  expect(resources[0]!.snapshot.value).toBeNull()
  const count = fixture.get.mock.calls.length
  resources[0]!.refresh(); await resources[1]!.readNow(true); visibility(true); visibility(false)
  await advance(120_000)
  expect(fixture.get).toHaveBeenCalledTimes(count)
  expect(vi.getTimerCount()).toBe(0)
})
it('shares one in-flight request and one trailing read across nested consumers', async () => {
  let resolve!: (value: unknown) => void
  fixture.get.mockImplementation(() => new Promise(r => {resolve = r}))
  render(); await advance(1000)
  expect(fixture.get).toHaveBeenCalledTimes(1)
  for (let i = 0; i < 20; i++) resources.forEach(r => r.refresh())
  resolve(response()); await advance(1000)
  expect(fixture.get).toHaveBeenCalledTimes(2)
  expect(resources[0]!.snapshot.value).toBe(resources[1]!.snapshot.value)
  wrappers.splice(0).forEach(w => w.unmount())
  resolve(response(true)); await advance(60_000)
  expect(resources[0]!.snapshot.value).toBeNull()
  expect(vi.getTimerCount()).toBe(0)
})
it('recovers initial errors without knowing any operation lifetime', async () => {
  fixture.get.mockRejectedValueOnce(Error('offline')).mockResolvedValueOnce({data: {data: {items: []}}}).mockImplementation(async () => response(true))
  render(); await advance(30_000)
  expect(resources[0]!.snapshot.value?.operations[0]?.terminal).toBe(true)
  expect(resources[0]!.error.value).toBeNull()
  expect(fixture.post).not.toHaveBeenCalled()
  expect(vi.getTimerCount()).toBe(0)
})
it('does not schedule beyond the bounded recovery window or bypass a longer Retry-After manually', async () => {
  fixture.get.mockRejectedValueOnce({response: {status: 503, headers: {'retry-after': '120'}}}).mockImplementation(async () => response(true))
  render(); await advance(100_000)
  expect(fixture.get).toHaveBeenCalledTimes(1)
  expect(vi.getTimerCount()).toBe(0)
  await resources[0]!.readNow(true)
  await advance(19_000); expect(fixture.get).toHaveBeenCalledTimes(1)
  await advance(2000); expect(fixture.get).toHaveBeenCalledTimes(2)
  expect(resources[0]!.error.value).toBeNull()
})
