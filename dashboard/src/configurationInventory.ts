export interface ConfigurationValue {
  status: string
  value?: string
}
export interface ConfigurationRow {
  key: string; type: string; group: string; workflow: string; owners: string[]
  dependencies: string[]; sensitive: boolean; editable: boolean
  file: ConfigurationValue
  running: (ConfigurationValue & {service: string; comparison: string})[]
  defaults: Record<string, string>; overrides: Record<string, string>
}
export interface ConfigurationAsset {
  name: string; group: string; workflow: string
  mounts: {service: string; status: string; type?: string; writable?: boolean}[]
}
export interface ConfigurationInventory {
  catalog?: ConfigurationRow[]; assets?: ConfigurationAsset[]; observed_at?: number
  unrecognized?: string[]; unrecognized_count?: number
}

const fieldLabels: Record<string, [string, string]> = {
  ADMIN_DB_POOL_SIZE: ['Admin retained connections', 'Admin kalıcı bağlantıları'],
  ADMIN_DB_MAX_OVERFLOW: ['Admin overflow connections', 'Admin ek bağlantıları'],
  CORE_DB_MAX_CONNS: ['Core connections', 'Core bağlantıları'],
  CORE_NANOMDM_DB_MAX_CONNS: ['Core MDM reader connections', 'Core MDM okuma bağlantıları'],
  DNS_DB_MAX_CONNS: ['DNS connections', 'DNS bağlantıları'],
  NANOMDM_DB_MAX_CONNS: ['NanoMDM connections', 'NanoMDM bağlantıları'],
  ACCESS_TOKEN_EXPIRE_MINUTES: ['Session duration in minutes', 'Oturum süresi (dakika)'],
  RP_NAME: ['Passkey display name', 'Geçiş anahtarı görünen adı'],
  DNS_UPSTREAM: ['Upstream DNS-over-HTTPS resolver', 'Üst DNS-over-HTTPS çözümleyicisi'],
  SCHOOL_TIMEZONE: ['Workspace time zone', 'Çalışma alanı saat dilimi'],
  EXPECTED_COUNTRY: ['Expected country', 'Beklenen ülke'],
  PLAY_INTEGRITY_REQUIRED: ['Require Play Integrity configuration', 'Play Integrity yapılandırmasını zorunlu kıl'],
  DNS_RATE_LIMIT_RATE: ['DNS requests per second', 'Saniyede DNS isteği'],
  DNS_RATE_LIMIT_BURST: ['DNS request burst', 'Ani DNS istek sınırı'],
  DNS_PREAUTH_RATE_LIMIT_RATE: ['DNS pre-authentication requests per second', 'Kimlik doğrulama öncesi saniyede DNS isteği'],
  DNS_PREAUTH_RATE_LIMIT_BURST: ['DNS pre-authentication burst', 'Kimlik doğrulama öncesi ani DNS istek sınırı'],
  MAX_WS_CONNS_PER_TEACHER: ['WebSocket connections per teacher', 'Öğretmen başına WebSocket bağlantısı'],
  SENTRY_TRACES_SAMPLE_RATE: ['Tracing sample rate', 'İzleme örnekleme oranı'],
  SENTRY_ENVIRONMENT: ['Error reporting environment', 'Hata raporlama ortamı'],
}
export function configurationFieldLabel(key: string, locale: string) {
  return fieldLabels[key]?.[locale === 'tr' ? 1 : 0] ?? key
}

const fieldHelp: Record<string, [string, string]> = {
  ACCESS_TOKEN_EXPIRE_MINUTES: ['7–30 days (10080–43200 minutes). Applies to newly issued or refreshed sessions.', '7–30 gün (10080–43200 dakika). Yeni oluşturulan veya yenilenen oturumlara uygulanır.'],
  EXPECTED_COUNTRY: ['Selects the default school timezone when no explicit timezone is set. TR defaults to Europe/Istanbul.', 'Açık bir saat dilimi ayarlanmadığında okulun varsayılan saat dilimini seçer. TR için varsayılan Europe/Istanbul olur.'],
}
export function configurationFieldHelp(key: string, locale: string) {
  return fieldHelp[key]?.[locale === 'tr' ? 1 : 0] ?? ''
}
