import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'

const homeSource = readFileSync(new URL('./HomeView.vue', import.meta.url), 'utf8')
const activitySource = readFileSync(new URL('../components/charts/DnsActivityArea.vue', import.meta.url), 'utf8')
const breakdownSource = readFileSync(new URL('../components/charts/DnsBreakdownPie.vue', import.meta.url), 'utf8')
const sharedPieSource = readFileSync(new URL('../components/charts/BreakdownPie.vue', import.meta.url), 'utf8')

describe('Home presentation contract', () => {
  it('keeps analytics flat and uses the proportional breakdown component', () => {
    const sources = [homeSource, activitySource, breakdownSource, sharedPieSource]

    expect(homeSource).toContain('<DnsBreakdownPie')
    expect(sources.every((source) => !source.includes('bg-gradient'))).toBe(true)
    expect(sources.every((source) => !source.includes('<linearGradient'))).toBe(true)
    expect(sources.every((source) => !source.includes('<filter'))).toBe(true)
    expect(sources.every((source) => !source.includes('shadow-['))).toBe(true)
  })
})
