export const SCREEN_TIME_FRESHNESS_MS = 5 * 60 * 1000

export function isScreenTimeSnapshotFresh(
  serverObservedAt: string | null | undefined,
  now = Date.now(),
  freshnessMs = SCREEN_TIME_FRESHNESS_MS,
): boolean {
  if (!serverObservedAt) return false
  const serverObservedAtMs = new Date(serverObservedAt).getTime()
  if (!Number.isFinite(serverObservedAtMs)) return false
  return now - serverObservedAtMs < freshnessMs
}

export function shouldAutoRequestScreenTime(
  serverObservedAt: string | null | undefined,
  hasPendingRequest: boolean,
  autoRefreshAttempted: boolean,
  now = Date.now(),
): boolean {
  if (hasPendingRequest || autoRefreshAttempted) return false
  return !isScreenTimeSnapshotFresh(serverObservedAt, now)
}
