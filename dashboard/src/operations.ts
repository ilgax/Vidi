import axios from 'axios'

// Independent cookie-authenticated client. Never attach the production JWT or impersonation header.
export const operationsApi = axios.create({baseURL: '/ops/api', timeout: 20000})

export interface Operation {
  id: string; host: string; action: string; status: string; created: number
  arguments: Record<string, unknown>; result: {message?: string; output?: string; data?: any; exit_code?: number}
}
export interface OperationsHost {
  id: string; name: string; role: string; online: boolean; active: boolean
  last_seen: number | null; revision: string; capabilities: string[]
  observation: {observed_at?: number; release?: string; recovery_required?: boolean; disk?: {total: number; free: number; used: number};
    memory?: {MemTotal: number; MemAvailable: number}; services?: {Service: string; State: string; Health: string}[];
    timers?: {name: string; available: boolean; status?: string}[];
    releases?: ReleaseObservation;
    backup_verification?: {available: boolean; latest?: VerificationReceipt | null; last_success?: VerificationReceipt | null}}
}
export interface ReleaseBundle {identity: string; release?: string; commit?: string}
export interface ReleaseAttempt {
  release: string; commit?: string; bundle: string; previous_release?: string; started_at: number
  status: 'activating' | 'deploying' | 'succeeded' | 'failed' | 'interrupted'; kind: 'deploy' | 'reconcile'
  finished_at?: number; exit_code?: number; active_bundle?: string; resumes_started_at?: number
  backup?: {snapshot_key: string; completed_at: number; release: string}
}
export interface ReleaseObservation {
  available: boolean; state: 'idle' | 'running' | 'interrupted' | 'recovery_required' | 'inconsistent' | 'unavailable'
  current?: ReleaseBundle; previous?: ReleaseBundle; latest?: ReleaseAttempt; last_success?: ReleaseAttempt; history?: ReleaseAttempt[]
}
export interface VerificationReceipt {
  status: 'running' | 'failed' | 'succeeded'; stage: string; started_at: number; completed_at: number | null; exit_code: number
  report?: {snapshot_key: string; snapshot_created_at: string | null; release: string | null; schema: {alembic: string | null; nanomdm: string | null}; database_checks: string} | null
}
export interface Capability {action: string; title: string; disruptive: boolean; description: string}

export function operationsError(error: any, fallback: string): string {
  return typeof error?.response?.data?.detail === 'string' ? error.response.data.detail : fallback
}

export function canRequest(host: OperationsHost | undefined, action: string, operations: Operation[]): boolean {
  return !!host?.active && host.online && host.capabilities.includes(action) &&
    !operations.some(operation => operation.host === host.id &&
      (['queued', 'running'].includes(operation.status) ||
       (operation.status === 'unknown' && !['diagnostics', 'logs', 'database', 'configuration', 'reconcile', 'restore_configuration'].includes(action))))
}
