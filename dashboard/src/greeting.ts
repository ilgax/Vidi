// Home page greeting: varied phrasing per part of the day, stable within one
// day and period so it does not change between visits, in the viewer's local time.
export type GreetingPeriod = 'late_night' | 'morning' | 'afternoon' | 'evening'

export function greetingPeriod(hour: number): GreetingPeriod {
  if (hour < 5) return 'late_night'
  if (hour < 12) return 'morning'
  if (hour < 18) return 'afternoon'
  return 'evening'
}

// FNV-1a keeps the pick deterministic for a given user, day and period.
function hash(value: string): number {
  let h = 0x811c9dc5
  for (let i = 0; i < value.length; i++) {
    h ^= value.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

export interface GreetingMessage {
  key: string
  params: Record<string, string>
}

// `variants` reports how many phrasings the current language has for a period;
// languages may differ, so the count is read from the locale, not fixed here.
export function greetingMessage(now: Date, name: string | null | undefined, seed: string, variants: (period: GreetingPeriod) => number): GreetingMessage {
  const period = greetingPeriod(now.getHours())
  const trimmed = name?.trim()
  const count = Math.max(0, Math.floor(variants(period)))
  if (!trimmed || count === 0) return { key: `console.greeting_${period}`, params: {} }
  const day = `${now.getFullYear()}-${now.getMonth()}-${now.getDate()}`
  // Late at night the weekday wish reads oddly, so it is only offered by day.
  const choices = count + (period === 'late_night' ? 0 : 1)
  const pick = hash(`${seed}|${day}|${period}`) % choices
  if (pick === count) return { key: `console.greetings.day_${now.getDay()}`, params: { name: trimmed } }
  return { key: `console.greetings.${period}.${pick}`, params: { name: trimmed } }
}
