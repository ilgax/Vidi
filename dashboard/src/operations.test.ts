import {describe, expect, it} from 'vitest'
import {canRequest, operationsApi, type OperationsHost, type Operation} from './operations'
const host = {id: 'host', active: true, online: true, capabilities: ['backup']} as OperationsHost
describe('Operations request admission', () => {
  it('requires a fresh enabled host capability and no unfinished operation', () => {
    expect(canRequest(host, 'backup', [])).toBe(true)
    expect(canRequest({...host, online: false}, 'backup', [])).toBe(false)
    expect(canRequest({...host, active: false}, 'backup', [])).toBe(false)
    expect(canRequest(host, 'shell', [])).toBe(false)
    for (const status of ['queued', 'running', 'unknown']) {
      expect(canRequest(host, 'backup', [{host: 'host', status} as Operation])).toBe(false)
    }
    expect(canRequest(host, 'backup', [{host: 'host', status: 'succeeded'} as Operation])).toBe(true)
  })
  it('uses a separate client without the production bearer token', () => {
    expect(operationsApi.defaults.baseURL).toBe('/ops/api')
    expect(operationsApi.defaults.headers.common.Authorization).toBeUndefined()
  })
})
