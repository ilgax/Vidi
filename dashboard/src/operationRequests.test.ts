// @vitest-environment jsdom
import {afterEach, describe, expect, it} from 'vitest'
import {forgetRequest, requestBody, savedRequests, saveRequest, type SavedOperationRequest} from './operationRequests'

const request: SavedOperationRequest = {host: 'production', action: 'apply_configuration', arguments: {changes: {ADMIN_DB_POOL_SIZE: '6'}}, revision: 'a'.repeat(64), key: '12345678-1234-1234-1234-123456789012'}
afterEach(() => localStorage.clear())
describe('Durable operation requests', () => {
  it('preserves the selected database session review across a lost response', () => {
    const databaseRequest = {...request, action: 'terminate_database_session', arguments: {inspection_id: 'a'.repeat(32), target: 'b'.repeat(64)}, review: {hostName: 'Production', release: 'v1.4.2', subject: 'vidi-core · PID 123 · Blocks: 2'}}
    saveRequest(localStorage, 'operator', databaseRequest)
    expect(savedRequests(localStorage, 'operator')[0]).toEqual(databaseRequest)
    expect(requestBody(databaseRequest)).not.toHaveProperty('review')
    expect(() => saveRequest(localStorage, 'operator', {...databaseRequest, review: {...databaseRequest.review, subject: 'Changed target'}})).toThrow('changed')
  })
  it('recovers the exact reviewed body after the in-memory request is lost, scoped to its operator', () => {
    saveRequest(localStorage, 'operator-a', structuredClone(request))
    const reopened = savedRequests(localStorage, 'operator-a')[0]!
    expect(requestBody(reopened)).toEqual(requestBody(request))
    expect(savedRequests(localStorage, 'operator-b')).toEqual([])
    saveRequest(localStorage, 'operator-a', reopened)
    expect(() => saveRequest(localStorage, 'operator-a', {...reopened, revision: 'b'.repeat(64)})).toThrow('changed')
    forgetRequest(localStorage, 'operator-a', reopened)
    expect(savedRequests(localStorage, 'operator-a')).toEqual([])
  })
  it('retains distinct requests from different tabs and rejects corrupted stored requests', () => {
    saveRequest(localStorage, 'operator', request)
    saveRequest(localStorage, 'operator', {...request, key: '22345678-1234-1234-1234-123456789012'})
    expect(savedRequests(localStorage, 'operator')).toHaveLength(2)
    localStorage.setItem(`vidi.operations.request.operator.${request.key}`, '{broken')
    expect(() => savedRequests(localStorage, 'operator')).toThrow()
  })
  it('fails before submission when browser storage refuses a write', () => {
    const storage = {getItem: () => null, setItem: () => {throw new Error('quota exceeded')}} as unknown as Storage
    expect(() => saveRequest(storage, 'operator', request)).toThrow('quota exceeded')
  })
})
