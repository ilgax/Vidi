// @vitest-environment jsdom
import {afterEach, beforeEach, expect, it, vi} from 'vitest'
import {createPinia, setActivePinia} from 'pinia'
import {useWsStore} from '../stores/ws'
import {invalidateRefreshScope} from './useRefreshResource'
import {recoverDeviceOperationSubmission, submitDeviceOperation} from './useDeviceOperations'
import {newRecoveryHint, readRecoveryHint, recoveryIdentity, submissionStorageKey, writeRecoveryHint} from './operationRecoveryHints'
const api = vi.hoisted(() => ({get: vi.fn(), post: vi.fn()}))
vi.mock('../api', () => ({default: api}))
class Socket {
  static OPEN = 1
  readyState = 0
  close() {this.readyState = 3}
  send() {}
}
const actor = '11111111-1111-4111-8111-111111111111'
const other = '22222222-2222-4222-8222-222222222222'
const client = '33333333-3333-4333-8333-333333333333'
const device = 'dvc_fixture'
const kind = 'ios_inventory'
const token = (sub = actor, ver = 0, exp = 1) => `fixture.${btoa(JSON.stringify({sub, ver, exp}))}.fixture`
const stores: ReturnType<typeof useWsStore>[] = []
function connect(jwt = token()) {
  localStorage.setItem('token', jwt)
  const store = useWsStore(); stores.push(store); store.connect(jwt)
  return store
}
function hint() {writeRecoveryHint(submissionStorageKey(device, kind), newRecoveryHint(client))}
function receipt(overrides = {}) {
  return {data: {data: {confirmed: true, operation: {
    protocol_version: 1, operation_id: 'op_00000000000000000000000000000001', kind, device_id: device,
    version: 2, state: 'verified', terminal: true, evidence: 'committed_snapshot', result_code: 'snapshot_committed',
    accepted_at: '2026-09-22T12:00:00Z', updated_at: '2026-09-22T12:00:01Z', expires_at: null, ...overrides,
  }}, meta: {server_time: '2026-09-22T12:00:01Z'}}}
}
beforeEach(() => {
  vi.useFakeTimers(); vi.setSystemTime(new Date('2026-09-22T12:00:00Z'))
  localStorage.clear(); sessionStorage.clear(); api.get.mockReset(); api.post.mockReset()
  setActivePinia(createPinia()); vi.stubGlobal('WebSocket', Socket)
  Object.defineProperty(document, 'hidden', {configurable: true, value: false})
  localStorage.setItem('token', token())
})
afterEach(() => {stores.splice(0).forEach(s => s.$dispose()); invalidateRefreshScope(); vi.unstubAllGlobals(); vi.useRealTimers()})
it('preserves an unresolved action through cold socket startup and recovers its terminal receipt', async () => {
  api.post.mockRejectedValue(Error('response lost')); api.get.mockRejectedValue(Error('lookup lost'))
  await expect(submitDeviceOperation(device, kind, '/refresh')).rejects.toThrow()
  const key = submissionStorageKey(device, kind)!
  const saved = readRecoveryHint(key)!
  expect(saved.operation_id).toBeUndefined()
  // Fresh store, as App creates on a cold start. Full page.reload is covered by
  // the production browser harness; this test also changes the memory counter.
  invalidateRefreshScope(true); invalidateRefreshScope(true); connect()
  expect(submissionStorageKey(device, kind)).toBe(key)
  expect(readRecoveryHint(key)).toEqual(saved)
  api.get.mockResolvedValue(receipt())
  const recovered = await recoverDeviceOperationSubmission(device, kind)
  expect(recovered?.data.meta.operation?.terminal).toBe(true)
  expect(api.get).toHaveBeenLastCalledWith('/teacher/operations/lookup', {params: {client_request_id: saved.client_request_id}})
  expect(api.post).toHaveBeenCalledTimes(1)
  expect(JSON.stringify(Object.entries(sessionStorage))).not.toContain(token())
})
it('preserves same-identity token rotation, but clears actor, version and effective-context changes', () => {
  const store = connect(); hint(); const key = submissionStorageKey(device, kind)!
  localStorage.setItem('token', token(actor, 0, 2)); store.connect(token(actor, 0, 2))
  expect(readRecoveryHint(key)).not.toBeNull()
  localStorage.setItem('token', token(actor, 1)); store.connect(token(actor, 1))
  expect(sessionStorage.length).toBe(0)
  hint(); localStorage.setItem('token', token(other)); store.connect(token(other)); expect(sessionStorage.length).toBe(0)
  hint(); localStorage.setItem('impersonate_id', actor); localStorage.setItem('impersonate_user', JSON.stringify({id: actor, role: 'teacher'}))
  store.connect(token(other)); expect(sessionStorage.length).toBe(0)
})
it.each(['actor', 'version', 'impersonation'])('rejects a foreign %s namespace during cold startup', context => {
  hint()
  if (context === 'impersonation') {localStorage.setItem('impersonate_id', other); localStorage.setItem('impersonate_user', JSON.stringify({id: other, role: 'teacher'}))}
  connect(context === 'actor' ? token(other) : context === 'version' ? token(actor, 1) : token())
  expect(sessionStorage.length).toBe(0)
})
it.each(['logout', 'ownership'])('clears hints and fences late recovery on %s', async change => {
  const store = connect(); hint()
  let resolve!: (value: unknown) => void
  api.get.mockImplementation(() => new Promise(r => {resolve = r}))
  const pending = recoverDeviceOperationSubmission(device, kind)
  const rejection = expect(pending).rejects.toThrow('identity changed')
  if (change === 'logout') store.disconnect(); else invalidateRefreshScope()
  resolve(receipt()); await rejection
  expect(sessionStorage.length).toBe(0)
  expect(api.post).not.toHaveBeenCalled()
})
it.each([{device_id: 'dvc_foreign'}, {kind: 'lock'}])('rejects a receipt for a different public target or family', async wrong => {
  hint(); api.get.mockResolvedValue(receipt(wrong))
  await expect(recoverDeviceOperationSubmission(device, kind)).rejects.toThrow()
  expect(readRecoveryHint(submissionStorageKey(device, kind))?.operation_id).toBeUndefined()
  expect(api.post).not.toHaveBeenCalled()
})
it.each([403, 404, 503])('keeps acceptance uncertain after lookup status %s', async status => {
  hint(); api.get.mockRejectedValue({response: {status}})
  await expect(recoverDeviceOperationSubmission(device, kind)).rejects.toBeDefined()
  expect(readRecoveryHint(submissionStorageKey(device, kind))?.client_request_id).toBe(client)
  expect(api.post).not.toHaveBeenCalled()
})
it('preserves successful no-change acceptance and recovery', async () => {
  api.post.mockResolvedValue({data: {data: []}})
  api.get.mockResolvedValue({data: {data: {confirmed: true, operation: null, kind, result_code: 'no_change'}}})
  expect((await submitDeviceOperation(device, kind, '/refresh')).data.meta.operation).toBeNull()
  expect(sessionStorage.length).toBe(0)
  hint(); expect((await recoverDeviceOperationSubmission(device, kind))?.data.meta.operation).toBeNull()
  expect(sessionStorage.length).toBe(0)
})
it('bounds retention and capacity, ignores obsolete data, and never persists an opaque token', async () => {
  const key = submissionStorageKey(device, kind)!
  sessionStorage.setItem(key, '{broken'); expect(readRecoveryHint(key)).toBeNull()
  sessionStorage.setItem(key, JSON.stringify({client_request_id: client})); expect(readRecoveryHint(key)).toBeNull()
  for (let i = 0; i < 70; i++) writeRecoveryHint(submissionStorageKey(`dvc_${i}`, kind), newRecoveryHint(client))
  expect(sessionStorage.length).toBe(64)
  hint(); await vi.advanceTimersByTimeAsync(24 * 60 * 60 * 1000)
  expect(() => readRecoveryHint(key)).toThrow('explicit action required')
  localStorage.setItem('token', 'opaque-credential')
  expect(recoveryIdentity()).toBeNull(); expect(submissionStorageKey(device, kind)).toBeNull()
  connect('opaque-credential'); expect(sessionStorage.length).toBe(0)
})
it('tolerates unavailable storage and does not persist action bodies', async () => {
  vi.stubGlobal('sessionStorage', {getItem() {throw Error('disabled')}, setItem() {throw Error('disabled')}})
  api.post.mockResolvedValue({data: {data: [], meta: {operation: {operation_id: receipt().data.data.operation.operation_id}}}})
  await expect(submitDeviceOperation(device, kind, '/refresh', {private: 'not stored'})).resolves.toBeDefined()
  await expect(recoverDeviceOperationSubmission(device, kind)).resolves.toBeNull()
})

it('allows ordinary refresh-on-open after a confirmed hint ages out', async () => {
  writeRecoveryHint(submissionStorageKey(device, kind), {...newRecoveryHint(client), operation_id: receipt().data.data.operation.operation_id})
  await vi.advanceTimersByTimeAsync(24 * 60 * 60 * 1000)
  await expect(recoverDeviceOperationSubmission(device, kind)).resolves.toBeNull()
  expect(sessionStorage.length).toBe(0)
  expect(api.get).not.toHaveBeenCalled()
})
