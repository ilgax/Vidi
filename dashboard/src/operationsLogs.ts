export const logSeverities = ['all', 'debug', 'info', 'warning', 'error', 'critical', 'unknown'] as const
export type LogSeverity = typeof logSeverities[number]
export interface LogQuery { service: string; since: number; until: number; severity: LogSeverity; request_id: string; device_id?: string; message_id?: string; command_uuid?: string; text?: string }
export interface LogEntry { timestamp: string | null; severity: Exclude<LogSeverity, 'all'>; request_id: string | null; message: string; service?: string; device_id?: string; message_id?: string; command_uuid?: string }
export interface LogCapture { format: 1; source: string; since: number; until: number; observed_at: number; severity: LogSeverity; request_id: string; limit: number; scanned: number; truncated: boolean; entries: LogEntry[]; failed_sources?: string[] }

export function logLocalTime(value: number): string {
  const date = new Date(value), pad = (part: number) => String(part).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
}
export function validLogQuery(query: LogQuery): boolean {
  for (const key of ['device_id','command_uuid'] as const) if (query[key] && !/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(query[key]!)) return false
  if (query.message_id && !/^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$/.test(query.message_id)) return false
  if (query.text && (query.text.length > 200 || /[\u0000-\u001f]/.test(query.text))) return false
  return Number.isInteger(query.since) && Number.isInteger(query.until) && query.since > 0 && query.until <= 4102444800 && query.until > query.since && query.until - query.since <= 86400 && logSeverities.includes(query.severity) && (!query.request_id || /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$/.test(query.request_id))
}
export function sameLogQuery(left: Record<string, unknown>, right: LogQuery): boolean {
  return (['service', 'since', 'until', 'severity', 'request_id', 'device_id', 'message_id', 'command_uuid', 'text'] as const).every(key => (left[key] ?? '') === (right[key] ?? ''))
}
export function exportLogCapture(capture: LogCapture): string {
  return [`Vidi logs: ${capture.source}`, `${new Date(capture.since * 1000).toISOString()} - ${new Date(capture.until * 1000).toISOString()}`, `Scanned: ${capture.scanned}; matched: ${capture.entries.length}; truncated: ${capture.truncated}`, '', ...capture.entries.map(row => `${row.timestamp ?? ''} ${row.message}`.trim())].join('\n') + '\n'
}
