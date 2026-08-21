export interface AndroidUpdatePolicyData {
  latest_release: string | null
  latest_version_code: number | null
  minimum_version_code: number
}

export type AndroidMinimumValidationError =
  | 'required'
  | 'integer'
  | 'negative'
  | 'above_latest'
  | 'latest_unavailable'

export interface AndroidMinimumValidation {
  value: number | null
  error: AndroidMinimumValidationError | null
}

export function parseAndroidMinimum(raw: string): number | null {
  const value = raw.trim()
  if (!/^\d+$/.test(value)) return null
  const parsed = Number(value)
  return Number.isSafeInteger(parsed) ? parsed : null
}

export function validateAndroidMinimum(
  raw: string,
  latestVersionCode: number | null,
): AndroidMinimumValidation {
  const trimmed = raw.trim()
  if (!trimmed) return {value: null, error: 'required'}
  if (!/^[-+]?\d+$/.test(trimmed)) return {value: null, error: 'integer'}

  const value = Number(trimmed)
  if (!Number.isSafeInteger(value)) return {value: null, error: 'integer'}
  if (value < 0) return {value, error: 'negative'}
  if (latestVersionCode === null && value > 0) return {value, error: 'latest_unavailable'}
  if (latestVersionCode !== null && value > latestVersionCode) return {value, error: 'above_latest'}
  return {value, error: null}
}

export function androidPolicySummary(
  latestVersionCode: number | null,
  minimumVersionCode: number,
): {key: string, params: Record<string, number>} {
  if (latestVersionCode === null) {
    return {key: 'android_updates.summary.no_latest', params: {}}
  }
  if (minimumVersionCode === 0) {
    return {
      key: 'android_updates.summary.minimum_disabled',
      params: {latest: latestVersionCode},
    }
  }
  if (minimumVersionCode === latestVersionCode) {
    return {
      key: 'android_updates.summary.minimum_is_latest',
      params: {latest: latestVersionCode, minimum: minimumVersionCode},
    }
  }
  return {
    key: 'android_updates.summary.minimum_range',
    params: {
      latest: latestVersionCode,
      minimum: minimumVersionCode,
      flexible_from: minimumVersionCode,
      flexible_to: latestVersionCode - 1,
    },
  }
}
