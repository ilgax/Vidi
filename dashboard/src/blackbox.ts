export interface BlackboxDevice {
  id: string; student_id: string; udid: string; student_name: string; name: string | null
  platform: string; model: string | null; os_version: string | null; enrolled_at: string
  removed_at: string | null; management_ready_at: string | null; last_management_checkin: string | null
  last_dns_at: string | null; last_private_relay_attempt_at: string | null
  last_ip: string | null; last_asn: string | null; last_ip_type: string | null
  protection_health: Record<string, unknown> | null; protection_health_reported_at: string | null
}
export interface BlackboxEvent { key: string; occurred_at: string; service: string; category: string; event_type: string; severity: string; source_record_type: string; source_record_id: string; evidence: Record<string, unknown> }
export interface BlackboxStage { key: string; label: string; service: string; status: 'confirmed' | 'failed' | 'unknown'; evidence: Record<string, unknown> | null }
export function relatedLogs(device: string, at?: string, service?: string, evidence: Record<string, unknown> = {}) {
  const center = at ? new Date(at).getTime() / 1000 : Date.now() / 1000
  const now = Math.floor(Date.now() / 1000)
  const query: Record<string, string> = { device_id: device, service: service === 'android' ? 'core' : service || 'all', since: String(Math.floor(center - 600)), until: String(Math.min(now, Math.floor(center + 600))) }
  for (const key of ['request_id', 'message_id', 'command_uuid']) if (typeof evidence[key] === 'string') query[key] = evidence[key]
  return { path: '/operations/logs', query }
}
export const stageSymbols = { confirmed: '✓', failed: '✗', unknown: '?' } as const

// Only frozen decision fields are used here, never the current device summary.
export function decisionReason(snapshot: Record<string, any>, turkish = false): string {
  if (snapshot.healthy) return turkish ? 'Bu kararda iyileşme kanıtı kaydedildi.' : 'Recovery evidence was recorded at this decision.'
  if (snapshot.unavailable) return turkish ? 'Bu kararda güncel kanıt yoktu; başarı doğrulanmadı.' : 'Current evidence was unavailable at this decision; success was not confirmed.'
  const seconds = snapshot.observed_elapsed_seconds
  const threshold = snapshot.rule_configuration?.attention_after
  if (typeof seconds === 'number' && typeof threshold === 'number' && threshold > 0) {
    return turkish
      ? `Kural ${seconds.toFixed(0)} izlenen saniye saydı. Kaydedilen ilgi eşiği ${threshold} saniyeydi. Sonuç: ${snapshot.state || 'unknown'}.`
      : `The rule counted ${seconds.toFixed(0)} monitored seconds. Its recorded attention threshold was ${threshold} seconds. Decision state: ${snapshot.state || 'unknown'}.`
  }
  return turkish ? 'Karar, aşağıdaki kaydedilmiş gözlemler ve kural yapılandırmasıyla verildi.' : 'The decision used the recorded observations and rule configuration below.'
}
