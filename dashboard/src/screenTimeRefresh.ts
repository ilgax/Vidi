export const SCREEN_TIME_FRESHNESS_MS = 5 * 60 * 1000

export function isScreenTimeSnapshotFresh(
  capturedAt: string | null | undefined,
  now = Date.now(),
  freshnessMs = SCREEN_TIME_FRESHNESS_MS,
): boolean {
  if (!capturedAt) return false
  const capturedAtMs = new Date(capturedAt).getTime()
  if (!Number.isFinite(capturedAtMs)) return false
  return now - capturedAtMs < freshnessMs
}

export function shouldAutoRequestScreenTime(
  capturedAt: string | null | undefined,
  hasPendingRequest: boolean,
  autoRefreshAttempted: boolean,
  now = Date.now(),
): boolean {
  if (hasPendingRequest || autoRefreshAttempted) return false
  return !isScreenTimeSnapshotFresh(capturedAt, now)
}
