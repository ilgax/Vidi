import {describe, expect, it} from 'vitest'
import {freshDatabaseInspection, type DatabaseInspection} from './databaseInspection'

describe('Database inspection eligibility', () => {
  const data = {summary: {}, inspected_at: 1000, host_revision: 'current'} as DatabaseInspection
  it('requires a fresh inspection for this online host revision', () => {
    expect(freshDatabaseInspection(data, 'current', true, 1060)).toBe(true)
    expect(freshDatabaseInspection(data, 'current', true, 1061)).toBe(false)
    expect(freshDatabaseInspection(data, 'current', true, 999)).toBe(false)
    expect(freshDatabaseInspection(data, 'changed', true, 1000)).toBe(false)
    expect(freshDatabaseInspection(data, 'current', false, 1000)).toBe(false)
    expect(freshDatabaseInspection(undefined, 'current', true, 1000)).toBe(false)
  })
})
