import {describe, expect, it} from 'vitest'
import {visibleOverviewItems} from './deviceDetailCollections'

describe('device detail overview collections', () => {
  const items = ['one', 'two', 'three', 'four', 'five', 'six']

  it('shows the compact subset and can expand without losing data', () => {
    expect(visibleOverviewItems(items, 5, false)).toEqual(items.slice(0, 5))
    expect(visibleOverviewItems(items, 5, true)).toEqual(items)
  })

  it('does not mutate the loaded collection while expanding or collapsing', () => {
    const original = [...items]
    const expanded = visibleOverviewItems(items, 5, true)
    expanded.shift()

    expect(items).toEqual(original)
  })
})
