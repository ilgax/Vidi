export function formatDeviceDate(iso: string): string {
  return new Date(iso).toLocaleDateString()
}

export function formatDeviceDateTime(iso: string): string {
  return new Date(iso).toLocaleString()
}

export function formatDeviceTime(iso: string): string {
  return new Date(iso).toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

export function formatDeviceLogTime(iso: string): string {
  return new Date(iso).toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

export interface RelativeTimeLabels {
  justNow: string
  minutesAgo: (minutes: number) => string
  hoursAgo: (hours: number) => string
  daysAgo: (days: number) => string
  unavailable: string
}

const defaultRelativeTimeLabels: RelativeTimeLabels = {
  justNow: 'Just now',
  minutesAgo: (minutes) => `${minutes} min ago`,
  hoursAgo: (hours) => `${hours}h ago`,
  daysAgo: (days) => `${days}d ago`,
  unavailable: 'None',
}

export function formatRelativeTime(
  iso: string | null | undefined,
  now = Date.now(),
  labels: RelativeTimeLabels = defaultRelativeTimeLabels,
): string {
  if (!iso) return labels.unavailable
  const timestamp = new Date(iso).getTime()
  if (!Number.isFinite(timestamp)) return labels.unavailable

  const ageMinutes = Math.floor(Math.max(0, now - timestamp) / 60_000)
  if (ageMinutes < 1) return labels.justNow
  if (ageMinutes < 60) return labels.minutesAgo(ageMinutes)

  const ageHours = Math.floor(ageMinutes / 60)
  if (ageHours < 24) return labels.hoursAgo(ageHours)
  return labels.daysAgo(Math.floor(ageHours / 24))
}
