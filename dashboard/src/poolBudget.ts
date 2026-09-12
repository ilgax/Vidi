export const poolKeys = ['ADMIN_DB_POOL_SIZE', 'ADMIN_DB_MAX_OVERFLOW', 'CORE_DB_MAX_CONNS', 'CORE_NANOMDM_DB_MAX_CONNS', 'DNS_DB_MAX_CONNS', 'NANOMDM_DB_MAX_CONNS'] as const
export interface PoolBudgetRow {key: string; service: string; value: number | null; replicas: number; source: 'configured' | 'contract_default' | 'invalid'}
export interface PoolBudgetSnapshot {
  format: 1; inspection_id: string; host_revision: string; observed_at: number
  configured: {rows: PoolBudgetRow[]; total: number | null}; proposed: {rows: PoolBudgetRow[]; total: number | null}
  running: {rows: {service: string; status: string; settings?: Record<string, number>}[]; total: number | null}
  live: {maximum: number; reserved: number; used: number; recovering: boolean; started: string}
  headroom: number; usable: number; safe: boolean; changes: Record<string, string>
}
