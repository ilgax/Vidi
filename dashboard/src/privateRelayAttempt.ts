export const PRIVATE_RELAY_RECENT_WINDOW_MS = 24 * 60 * 60 * 1000

export type PrivateRelayAttemptState = 'none' | 'recent' | 'previous'

export function privateRelayAttemptStateFor(
  attemptedAt: string | null,
  now = Date.now(),
): PrivateRelayAttemptState {
  if (!attemptedAt) return 'none'

  const timestamp = Date.parse(attemptedAt)
  if (Number.isNaN(timestamp) || timestamp < now - PRIVATE_RELAY_RECENT_WINDOW_MS) {
    return 'previous'
  }
  return 'recent'
}
