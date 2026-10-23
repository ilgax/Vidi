export interface DevSettings {
  dev_mode: boolean
  bypass_blocking: boolean
  stealth_mode: boolean
  hidden_packages: string[]
}
export interface DevState {
  device_id: string
  revision: number
  desired: DevSettings
  applied_revision: number
  actual: DevSettings | null
  reported_at: string | null
  apply_error: string
  status: 'pending' | 'synced' | 'error'
}
export interface Factor { id: string; legacy: boolean }
export interface DevPolicy { factors: string[]; available_factors: Factor[] }

export function devStateStatus(state: DevState): 'pending' | 'synced' | 'error' {
  if (state.apply_error) return 'error'
  const actual = state.actual
  if (!actual || state.applied_revision !== state.revision || !state.reported_at) return 'pending'
  return actual.dev_mode === state.desired.dev_mode &&
    actual.bypass_blocking === state.desired.bypass_blocking &&
    actual.stealth_mode === state.desired.stealth_mode &&
    [...actual.hidden_packages].sort().join('\n') === [...state.desired.hidden_packages].sort().join('\n')
    ? 'synced' : 'pending'
}
