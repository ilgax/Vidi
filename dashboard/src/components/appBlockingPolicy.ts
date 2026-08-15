export type AppBlockingScope = 'teacher' | 'student' | 'device'
export type AppBlockingTargeting = 'all_students' | 'student'
export type AppBlockingPlatform = 'android' | 'ios'
export type AppBlockingRuleType = 'always_block' | 'temporary_block' | 'daily_allowance' | 'weekly_allowance' | 'curfew'

export const appBlockingRuleTypes: AppBlockingRuleType[] = ['always_block', 'temporary_block', 'daily_allowance', 'weekly_allowance', 'curfew']

export function supportedAppBlockingRuleTypes(platform: AppBlockingPlatform): AppBlockingRuleType[] {
  return platform === 'ios' ? ['always_block', 'temporary_block'] : appBlockingRuleTypes
}

export function isAppBlockingRuleSupported(platform: AppBlockingPlatform, ruleType: AppBlockingRuleType): boolean {
  return supportedAppBlockingRuleTypes(platform).includes(ruleType)
}

export function isValidAppBlockingIdentifier(platform: AppBlockingPlatform, value: string): boolean {
  const identifier = value.trim()
  if (platform === 'android') return /^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)+$/.test(identifier)
  // iOS bundle identifiers: reverse-DNS, dot-separated components of the
  // documented alphanumeric-plus-hyphen character set. Apple does not require a
  // leading letter, so a numeric-leading component (com.vendor.3dapp) is valid.
  const parts = identifier.split('.')
  return parts.length >= 2 && parts.every(part => /^[A-Za-z0-9-]+$/.test(part))
}

export interface AppBlockingRuleVisibility {
  mode?: string
  effective_mode?: string
}

export interface AppBlockingCatalogEntry {
  package_name: string
  app_label?: string | null
  pending?: boolean
  rules: Record<string, AppBlockingRuleVisibility | undefined>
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

// Android retains its established focused list of configured/effective apps.
// iOS inventory identifiers must remain actionable before a teacher creates the
// first Phase 1 rule, otherwise MDM inventory cannot seed an iOS policy.
export function filterAppBlockingCatalog<T extends AppBlockingCatalogEntry>(
  platform: AppBlockingPlatform,
  apps: T[],
  search: string,
): T[] {
  const eligible = platform === 'ios'
    ? apps
    : apps.filter(app => hasAppBlockingRule(app.rules, app.pending === true))
  const needle = search.trim().toLowerCase()
  if (!needle) return eligible
  return eligible.filter(app => `${app.package_name} ${app.app_label || ''}`.toLowerCase().includes(needle))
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
