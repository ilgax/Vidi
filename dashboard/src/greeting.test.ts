import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'
import {greetingMessage, greetingPeriod, type GreetingPeriod} from './greeting'

const at = (hour: number, day = 30, minute = 0) => new Date(2026, 8, day, hour, minute)
const read = (locale: string) => JSON.parse(readFileSync(new URL(`./i18n/locales/${locale}.json`, import.meta.url), 'utf8'))
const locales = {en: read('en'), tr: read('tr')}
const counts = (messages: any) => (period: GreetingPeriod) => messages.console.greetings[period].length
const en = counts(locales.en)

describe('home greeting', () => {
  it('uses the viewer\'s local hour, with a late-night period after midnight', () => {
    expect(greetingPeriod(1)).toBe('late_night')
    expect(greetingPeriod(4)).toBe('late_night')
    expect(greetingPeriod(5)).toBe('morning')
    expect(greetingPeriod(11)).toBe('morning')
    expect(greetingPeriod(12)).toBe('afternoon')
    expect(greetingPeriod(17)).toBe('afternoon')
    expect(greetingPeriod(18)).toBe('evening')
    expect(greetingPeriod(23)).toBe('evening')
    expect(greetingMessage(at(1), 'dev', 'user', en).key).toMatch(/^console\.greetings\.late_night\.\d$/)
  })

  it('stays the same within one day and period but can change across days', () => {
    const first = greetingMessage(at(9), 'dev', 'user', en)
    expect(greetingMessage(at(10, 30, 45), 'dev', 'user', en)).toEqual(first)
    const week = Array.from({length: 7}, (_, i) => greetingMessage(at(9, 20 + i), 'dev', 'user', en).key)
    expect(new Set(week).size).toBeGreaterThan(1)
  })

  it('never wishes a happy weekday late at night', () => {
    for (let day = 1; day <= 28; day++) expect(greetingMessage(at(2, day), 'dev', 'user', en).key).not.toContain('.day_')
  })

  it('falls back to a nameless greeting and names only the trimmed first name', () => {
    expect(greetingMessage(at(1), '  ', 'user', en)).toEqual({key: 'console.greeting_late_night', params: {}})
    expect(greetingMessage(at(9), null, 'user', en).key).toBe('console.greeting_morning')
    expect(greetingMessage(at(9), 'dev', 'user', () => 0).key).toBe('console.greeting_morning')
    expect(greetingMessage(at(9), ' dev ', 'user', en).params).toEqual({name: 'dev'})
  })

  it('only picks phrases that exist in each language', () => {
    for (const messages of Object.values(locales)) {
      for (let day = 1; day <= 60; day++) {
        for (const hour of [1, 9, 14, 20]) {
          for (const name of ['dev', null]) {
            const {key} = greetingMessage(new Date(2026, 8, day, hour), name, 'seed-' + day, counts(messages))
            const value = key.split('.').reduce((node: any, part) => node?.[part], messages)
            expect(typeof value, key).toBe('string')
          }
        }
      }
    }
  })

  it('keeps the chosen wording and none of the retired phrases', () => {
    const all = JSON.stringify([locales.en.console.greetings, locales.tr.console.greetings])
    for (const retired of ['Burning the midnight oil', 'Hope your day is going well', 'Winding down', 'Günün nasıl geçiyor', 'Güne hazır mısın', 'Günü kapatıyor musun', 'Akşamın hayırlı olsun', 'Hayırlı sabahlar']) {
      expect(all).not.toContain(retired)
    }
    expect(locales.tr.console.greetings.morning).toContain('İyi sabahlar, {name}')
  })
})
