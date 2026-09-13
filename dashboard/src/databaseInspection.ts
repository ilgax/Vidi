export interface DatabaseSession {
  pid: number; application: string; state: string; target: string
  transaction_age_seconds: number; query_age_seconds: number; wait_type: string
  blocking_count: number; blockers: number[]; can_cancel: boolean; can_terminate: boolean
}
export interface DatabaseInspection {
  inspection_id: string; host_revision: string; inspected_at: number
  summary: {observed_at: number; max_connections: number; reserved: number; connections: number; blocked: number; idle_transactions: number; truncated: boolean; database_bytes: number; recovering: boolean}
  applications: {application: string; state: string; connections: number}[]
  sessions: DatabaseSession[]
  tables: {name: string; bytes: number; live_rows: number; dead_rows: number; last_vacuum_at: number | null; last_analyze_at: number | null}[]
}
export function freshDatabaseInspection(data: DatabaseInspection | undefined, revision: string, online: boolean, now: number) {
  return !!data?.summary && online && data.host_revision === revision && now >= data.inspected_at && now - data.inspected_at <= 60
}
