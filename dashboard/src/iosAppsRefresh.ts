export const IOS_APPS_POLL_INTERVAL_MS = 3000
export const IOS_APPS_POLL_TIMEOUT_MS = 60000

// A refresh is complete only when the persisted full-inventory timestamp moves
// forward. App count, app contents and array equality are not completion signals.
export function isNewerInstalledAppsTimestamp(
  previous: string | null | undefined,
  next: string | null | undefined,
): boolean {
  if (!next) return false
  if (!previous) return true
  const previousMs = Date.parse(previous)
  const nextMs = Date.parse(next)
  if (Number.isFinite(previousMs) && Number.isFinite(nextMs)) return nextMs > previousMs
  return next !== previous
}

// The browser stops watching after this dashboard-only window. The server-side
// MDM command is not cancelled or failed by this timeout.
export function iosAppsPollTimedOut(
  startedAt: number,
  now: number,
  timeoutMs: number = IOS_APPS_POLL_TIMEOUT_MS,
): boolean {
  return now - startedAt >= timeoutMs
}