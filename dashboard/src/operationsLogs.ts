export const logSeverities = ['all', 'debug', 'info', 'warning', 'error', 'critical', 'unknown'] as const
export type LogSeverity = typeof logSeverities[number]
export interface LogQuery { service: string; since: number; until: number; severity: LogSeverity; request_id: string }
export interface LogEntry { timestamp: string | null; severity: Exclude<LogSeverity, 'all'>; request_id: string | null; message: string }
export interface LogCapture { format: 1; source: string; since: number; until: number; observed_at: number; severity: LogSeverity; request_id: string; limit: number; scanned: number; truncated: boolean; entries: LogEntry[] }

export function logLocalTime(value: number): string {
  const date = new Date(value), pad = (part: number) => String(part).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
}
export function validLogQuery(query: LogQuery): boolean {
  return Number.isInteger(query.since) && Number.isInteger(query.until) && query.since > 0 && query.until <= 4102444800 && query.until > query.since && query.until - query.since <= 86400 && logSeverities.includes(query.severity) && (!query.request_id || /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$/.test(query.request_id))
}
export function sameLogQuery(left: Record<string, unknown>, right: LogQuery): boolean {
  return (['service', 'since', 'until', 'severity', 'request_id'] as const).every(key => left[key] === right[key])
}
export function exportLogCapture(capture: LogCapture): string {
  return [`Vidi logs: ${capture.source}`, `${new Date(capture.since * 1000).toISOString()} - ${new Date(capture.until * 1000).toISOString()}`, `Scanned: ${capture.scanned}; matched: ${capture.entries.length}; truncated: ${capture.truncated}`, '', ...capture.entries.map(row => `${row.timestamp ?? ''} ${row.message}`.trim())].join('\n') + '\n'
}
