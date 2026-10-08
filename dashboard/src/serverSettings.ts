// Server settings a developer edits here instead of the server .env file.
// The admin API validates every value (services/admin/app/core/runtime_settings.py).

export type ServerSettingValue = string | number | boolean
export type ServerSettingSource = 'dashboard' | 'env' | 'default'

export interface ServerSetting {
  key: string
  group: string
  kind: 'text' | 'integer' | 'decimal' | 'boolean'
  services: string[]
  live: boolean
  value: ServerSettingValue
  source: ServerSettingSource
  env_value: ServerSettingValue | null
  default: ServerSettingValue
}

export interface ServerSettingsResponse {
  refresh_seconds: number
  settings: ServerSetting[]
}

type Copy = [en: string, tr: string]

const GROUPS: Record<string, Copy> = {
  media: ['Media categories', 'Medya kategorileri'],
  access: ['Sign-in and passkeys', 'Giriş ve geçiş anahtarları'],
  school: ['School', 'Okul'],
  devices: ['Devices', 'Cihazlar'],
  dns: ['DNS', 'DNS'],
  operations: ['Operations', 'Operasyonlar'],
  telemetry: ['Error reporting', 'Hata raporlama'],
}

const LABELS: Record<string, Copy> = {
  MEDIA_CATEGORY_MODEL: ['Gemini model', 'Gemini modeli'],
  MEDIA_CATEGORY_RPM: ['Gemini requests per minute', 'Dakika başına Gemini isteği'],
  MEDIA_CATEGORY_SEARCH_MODEL: ['Gemini model for Google Search', 'Google Arama için Gemini modeli'],
  MEDIA_CATEGORY_SEARCH_BELOW: ['Search when less sure than (%)', 'Şundan az eminse ara (%)'],
  MEDIA_CATEGORY_SEARCHES_PER_DAY: ['Google Searches per day', 'Günlük Google Arama sayısı'],
  ACCESS_TOKEN_EXPIRE_MINUTES: ['Session length in minutes', 'Oturum süresi (dakika)'],
  RP_NAME: ['Passkey display name', 'Geçiş anahtarı görünen adı'],
  ANDROID_PACKAGE_NAME: ['Android application id', 'Android uygulama kimliği'],
  ANDROID_RELEASE_CERT_SHA256: ['GitHub APK signing certificate SHA-256', 'GitHub APK imza sertifikası SHA-256'],
  ANDROID_PLAY_APP_SIGNING_CERT_SHA256: ['Play app signing certificate SHA-256', 'Play uygulama imzalama sertifikası SHA-256'],
  OPS_PUBLIC_ORIGIN: ['Operations console address', 'Operasyon konsolu adresi'],
  SCHOOL_TIMEZONE: ['School timezone', 'Okul saat dilimi'],
  DEVICE_OFFLINE_HOURS: ['Hours without contact before a device is offline', 'Cihazın çevrimdışı sayılması için temas olmayan saat'],
  DNS_SILENCE_MINUTES: ['Minutes without DNS before a device is silent', 'Cihazın sessiz sayılması için DNS olmayan dakika'],
  MAX_WS_CONNS_PER_TEACHER: ['Live connections per teacher', 'Öğretmen başına canlı bağlantı'],
  IOS_DNS_V2_ENABLED: ['iOS DNS v2 for new enrollments', 'Yeni kayıtlar için iOS DNS v2'],
  DNS_UPSTREAM: ['Upstream DNS-over-HTTPS resolver', 'Üst DNS-over-HTTPS çözümleyici'],
  DNS_RATE_LIMIT_RATE: ['DNS requests per second per device', 'Cihaz başına saniyede DNS isteği'],
  DNS_RATE_LIMIT_BURST: ['DNS burst per device', 'Cihaz başına DNS patlaması'],
  DNS_PREAUTH_RATE_LIMIT_RATE: ['Unverified DNS requests per second per address', 'Adres başına saniyede doğrulanmamış DNS isteği'],
  DNS_PREAUTH_RATE_LIMIT_BURST: ['Unverified DNS burst per address', 'Adres başına doğrulanmamış DNS patlaması'],
  DNS_V2_PREDB_RATE_LIMIT_RATE: ['DNS v2 requests per second per address', 'Adres başına saniyede DNS v2 isteği'],
  DNS_V2_PREDB_RATE_LIMIT_BURST: ['DNS v2 burst per address', 'Adres başına DNS v2 patlaması'],
  RUNNER_HEALTH_EXPECTED_HOSTS: ['Expected runner hosts (comma separated)', 'Beklenen çalıştırıcı sunucular (virgülle ayrılmış)'],
  SENTRY_ENVIRONMENT: ['Sentry environment', 'Sentry ortamı'],
  SENTRY_TRACES_SAMPLE_RATE: ['Sentry trace sample rate (0 to 1)', 'Sentry iz örnekleme oranı (0–1)'],
}

const HELP: Record<string, Copy> = {
  MEDIA_CATEGORY_MODEL: ['Empty turns YouTube categorization off. GEMINI_API_KEY stays in .env.', 'Boş bırakılırsa YouTube kategorilendirme kapanır. GEMINI_API_KEY .env içinde kalır.'],
  MEDIA_CATEGORY_RPM: ['Keep under the key’s free-tier limit in AI Studio.', 'Anahtarın AI Studio ücretsiz katman sınırının altında tutun.'],
  MEDIA_CATEGORY_SEARCH_MODEL: ['Uncertain videos are asked again with Google Search. Free only on Gemini 2.5 models; empty turns it off.', 'Emin olunamayan videolar Google Arama ile yeniden sorulur. Yalnızca Gemini 2.5 modellerinde ücretsizdir; boş bırakılırsa kapanır.'],
  MEDIA_CATEGORY_SEARCH_BELOW: ['0 turns searching off.', '0 aramayı kapatır.'],
  MEDIA_CATEGORY_SEARCHES_PER_DAY: ['The free tier allows 500 a day, shared by Gemini 2.5 Flash and Flash-Lite.', 'Ücretsiz katman günde 500’e izin verir; Gemini 2.5 Flash ve Flash-Lite ortak kullanır.'],
  ACCESS_TOKEN_EXPIRE_MINUTES: ['7 to 30 days (10080 to 43200). Applies to new or refreshed sessions.', '7–30 gün (10080–43200). Yeni veya yenilenen oturumlara uygulanır.'],
  ANDROID_PLAY_APP_SIGNING_CERT_SHA256: ['From Play Console app signing, not the upload key. Update this after a Play key rotation.', 'Yükleme anahtarı değil, Play Console uygulama imzalama anahtarı. Play anahtarı değişince güncelleyin.'],
  IOS_DNS_V2_ENABLED: ['Turn on only after the DNS v2 host has DNS records and a certificate.', 'Yalnızca DNS v2 sunucusunun DNS kayıtları ve sertifikası hazır olduğunda açın.'],
  DNS_UPSTREAM: ['DNS switches only after the new resolver answers a test query.', 'DNS, yeni çözümleyici bir test sorgusunu yanıtladıktan sonra geçiş yapar.'],
}

const pick = (copy: Copy, locale: string) => (locale === 'tr' ? copy[1] : copy[0])

export const groupLabel = (group: string, locale: string) => pick(GROUPS[group] ?? [group, group], locale)
export const settingLabel = (key: string, locale: string) => pick(LABELS[key] ?? [key, key], locale)
export const settingHelp = (key: string, locale: string) => (HELP[key] ? pick(HELP[key], locale) : '')

export const serverSettingsCopy = (locale: string, refreshSeconds = 30) => locale === 'tr' ? {
  title: 'Sunucu ayarları',
  help: `Bu değerler sunucu .env dosyasındakilerin yerine geçer. Kaydedilen bir değer ${refreshSeconds} saniye içinde uygulanır; kaldırırsanız .env değeri geri gelir.`,
  loading: 'Ayarlar yükleniyor…', failed: 'Sunucu ayarları yüklenemedi veya kaydedilemedi.', retry: 'Yeniden dene',
  save: 'Değişiklikleri kaydet', saved: 'Kaydedildi.', reset: '.env değerini kullan',
  sources: {dashboard: 'Burada kaydedildi', env: '.env dosyasından', default: 'Varsayılan'} as Record<ServerSettingSource, string>,
  envValue: '.env değeri', defaultValue: 'Varsayılan', restart: 'Servis yeniden başlatıldığında uygulanır.', on: 'Açık',
} : {
  title: 'Server settings',
  help: `These values replace the ones in the server .env file. A saved value applies within ${refreshSeconds} seconds; removing it brings back the .env value.`,
  loading: 'Loading settings…', failed: 'Could not load or save server settings.', retry: 'Retry',
  save: 'Save changes', saved: 'Saved.', reset: 'Use .env value',
  sources: {dashboard: 'Saved here', env: 'From .env', default: 'Default'} as Record<ServerSettingSource, string>,
  envValue: '.env value', defaultValue: 'Default', restart: 'Applies when the service restarts.', on: 'On',
}

export function groupSettings(settings: ServerSetting[]): Array<[string, ServerSetting[]]> {
  const groups = new Map<string, ServerSetting[]>()
  for (const setting of settings) groups.set(setting.group, [...(groups.get(setting.group) ?? []), setting])
  return [...groups.entries()]
}

// Inputs hold strings; convert back to the type the API expects.
export function toInput(setting: ServerSetting): string | boolean {
  return setting.kind === 'boolean' ? Boolean(setting.value) : String(setting.value ?? '')
}

export function fromInput(setting: ServerSetting, input: string | boolean): ServerSettingValue {
  if (setting.kind === 'boolean') return Boolean(input)
  if (setting.kind === 'integer' || setting.kind === 'decimal') {
    // Leave unparsable input as text so the API rejects it; NaN would be sent
    // as null, which means "remove the saved value".
    const text = String(input).trim(), number = Number(text)
    return text === '' || Number.isNaN(number) ? text : number
  }
  return String(input).trim()
}

export function changedSettings(settings: ServerSetting[], draft: Record<string, string | boolean>): Record<string, ServerSettingValue> {
  const changes: Record<string, ServerSettingValue> = {}
  for (const setting of settings) {
    if (!(setting.key in draft)) continue
    const value = fromInput(setting, draft[setting.key])
    if (value !== setting.value) changes[setting.key] = value
  }
  return changes
}

export function settingsError(cause: unknown, fallback: string, locale: string): string {
  const detail = (cause as {response?: {data?: {detail?: unknown}}})?.response?.data?.detail
  const errors = (detail as {errors?: Record<string, string>} | undefined)?.errors
  if (errors && typeof errors === 'object') {
    return Object.entries(errors).map(([key, message]) => `${settingLabel(key, locale)}: ${message}`).join('\n')
  }
  return typeof detail === 'string' ? detail : fallback
}
