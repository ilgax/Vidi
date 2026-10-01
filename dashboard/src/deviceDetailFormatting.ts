// Long-form dates ("14 September 2026") for standalone values such as the
// enrollment date. English uses the day-first en-GB order.
export function formatDeviceDate(iso: string, locale?: string): string {
  return new Date(iso).toLocaleDateString(locale?.startsWith('tr') ? 'tr-TR' : 'en-GB', {
    day: 'numeric',
    month: 'long',
    year: 'numeric',
  })
}

// Compact dd/mm/yyyy dates for dense rows and timestamps.
export function formatDeviceShortDate(iso: string): string {
  const date = new Date(iso)
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${pad(date.getDate())}/${pad(date.getMonth() + 1)}/${date.getFullYear()}`
}

export function formatDeviceDateTime(iso: string): string {
  return `${formatDeviceShortDate(iso)} ${formatDeviceTime(iso)}`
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
