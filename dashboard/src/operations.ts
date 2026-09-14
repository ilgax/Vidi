import axios from 'axios'
import type {ResourceObservation} from './resourceUsage'

// Independent cookie-authenticated client. Never attach the production JWT or impersonation header.
export const operationsApi = axios.create({baseURL: '/ops/api', timeout: 20000})

export interface Operation {
  id: string; host: string; action: string; status: string; created: number
  arguments: Record<string, unknown>; result: {message?: string; output?: string; data?: any; exit_code?: number;
    public_checks?: {status: 'waiting' | 'passed' | 'unverified'; local_services_healthy: boolean; public_endpoints_healthy: boolean; started_at: number; observed_at: number}}
}
export interface OperationsHost {
  id: string; name: string; role: string; online: boolean; active: boolean
  last_seen: number | null; revision: string; capabilities: string[]
  observation: ResourceObservation & {operations_release?: {release: string; commit: string} | null; release?: string; recovery_required?: boolean;
    services?: {Service: string; State: string; Health: string}[];
    timers?: BackupTimer[];
    releases?: ReleaseObservation;
    host_maintenance?: MaintenanceObservation;
    backup_verification?: {available: boolean; latest?: VerificationReceipt | null; last_success?: VerificationReceipt | null}}
}
export interface BackupTimer {
  name: string; available: boolean; status?: string; revision?: string; repairable?: boolean;
  repair_issue?: string | null; definitions_match?: boolean; ready?: boolean;
  active?: string; enabled?: string; service_state?: string; service_result?: string; service_exit?: string;
}
export interface MaintenanceObservation {
  scheduling_supported?: boolean
  update_coordination?: 'ready' | 'busy' | 'unavailable'
  supported: boolean; os: 'Ubuntu 24.04' | 'unsupported' | 'unavailable'; reboot_required?: boolean | null; receipt_unavailable?: boolean
  current?: {id: string; release: string; created: number; updated: number;
    stage: 'preparing' | 'backup' | 'draining' | 'updating' | 'awaiting_reboot' | 'restoring' | 'ready' | 'recovery_required';
    kind?: 'reboot' | 'security_updates' | 'database_restart'; database_restart_confirmed?: boolean; package_count?: number | null; package_stage?: 'prepared' | 'installing' | 'installed' | 'recovery_required' | null;
    package_cleanup?: 'complete' | 'unavailable' | null;
    window_skipped?: boolean;
    reboot_requested_at?: number | null; local_completed_at?: number | null; reboot_confirmed: boolean; failure?: string | null; backup_snapshot?: string}
}
export interface SecurityPackage {
  name: string; installed: string | null; candidate: string; sha256: string; security: boolean
}
export interface SecurityUpdateSnapshot {
  format: 1; available: true; observed_at: number; distribution: 'Ubuntu 24.04';
  packages: SecurityPackage[]; count: number; held_count: number; fingerprint: string;
  reboot_required: boolean; index_freshness: 'fresh' | 'unverified'; index_refreshed_at: number | null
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
export interface OperationsUser {
  id: string; name: string; verified_until: number; passkeys: {id: string; name: string}[]
  recovery_session: boolean; recovery_codes: {ready: boolean; remaining: number; created: number | null}
}
export const readOnlyOperations = ['diagnostics', 'logs', 'search_logs', 'database', 'database_policies', 'pool_budget', 'configuration', 'operations_configuration', 'backup_inventory', 'host_maintenance', 'security_updates']

export function operationsError(error: any, fallback: string): string {
  return typeof error?.response?.data?.detail === 'string' ? error.response.data.detail : fallback
}

export function canRequest(host: OperationsHost | undefined, action: string, operations: Operation[]): boolean {
  return !!host?.active && host.online && host.capabilities.includes(action) &&
    !operations.some(operation => operation.host === host.id &&
      (['queued', 'running'].includes(operation.status) ||
       (operation.status === 'unknown' && !['diagnostics', 'logs', 'search_logs', 'database', 'database_policies', 'pool_budget', 'configuration', 'operations_configuration', 'reconcile', 'restore_configuration', 'host_maintenance', 'resume_host_maintenance', 'security_updates'].includes(action))))
}
