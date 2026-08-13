export type AppBlockingScope = 'teacher' | 'student' | 'device'
export type AppBlockingTargeting = 'all_students' | 'student'

export interface AppBlockingRuleVisibility {
  mode?: string
  effective_mode?: string
}

export function hasAppBlockingRule(
  rules: Record<string, AppBlockingRuleVisibility | undefined>,
  pending = false,
): boolean {
  if (pending) return true
  return Object.values(rules).some(rule =>
    Boolean(rule) && (rule?.mode !== 'inherit' || (rule?.effective_mode ?? 'none') !== 'none')
  )
}

export function resolveAppBlockingScope(
  targeting: AppBlockingTargeting,
  applyTo: string,
  selectedDeviceIds: string[],
): AppBlockingScope {
  if (targeting === 'all_students') return 'teacher'
  return applyTo !== 'all' && selectedDeviceIds.includes(applyTo) ? 'device' : 'student'
}

export function parseAppBlockingDays(value: string): number[] | null {
  const values = value.split(',').map(item => item.trim()).filter(Boolean).map(Number)
  if (
    values.length === 0 ||
    values.some(day => !Number.isInteger(day) || day < 0 || day > 6) ||
    new Set(values).size !== values.length
  ) return null
  return [...new Set(values)].sort((a, b) => a - b)
}

export function isValidAppBlockingDuration(value: number | null): boolean {
  return Number.isInteger(value) && value !== null && value >= 1 && value <= 10080
}

export function isValidAppBlockingTime(value: string): boolean {
  const match = /^(\d{2}):(\d{2})$/.exec(value)
  if (!match) return false
  const hours = Number(match[1])
  const minutes = Number(match[2])
  return hours >= 0 && hours <= 23 && minutes >= 0 && minutes <= 59
}
