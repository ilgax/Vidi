export function iosBatteryPercentage(level: number | null | undefined): number | null {
  if (level === null || level === undefined || !Number.isFinite(level)) return null
  if (level < 0 || level > 1) return null
  return Math.round(level * 100)
}
