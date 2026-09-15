export interface IOSDNSConfig {
  auth_mode?: 'mtls_legacy' | 'url_credential_v2'
  url_string_probe?: 'http://captive.apple.com/hotspot-detect.html' | null
  payload_scope: 'System'
  dns_protocol: 'HTTPS'
  include_server_url: boolean
  server_addresses: string[] | null
  include_identity: boolean
  on_demand_action: 'Connect' | null
  supplemental_match_domains: string[] | null
  allow_failover: boolean | null
}
export interface IOSDNSSnapshot extends IOSDNSConfig { server_url: string | null }
export interface IOSDNSDefaults {
  config: IOSDNSConfig
  safe_default: IOSDNSConfig
  managed_server_url: string
  preview: string
}
export const cloneDNS = (config: IOSDNSConfig): IOSDNSConfig => JSON.parse(JSON.stringify(config))

export function dnsValidationError(error: any, fallback: string): string {
  const detail = error?.response?.data?.detail
  if (!Array.isArray(detail)) return fallback
  const messages = detail.filter(item => Array.isArray(item.loc) && typeof item.msg === 'string')
    .map(item => `${item.loc.filter((part: unknown) => part !== 'body' && part !== 'ios_dns_config').join('.')}: ${item.msg}`)
  return messages.length ? `${fallback} ${messages.join('; ')}` : fallback
}

export function dnsSummary(config: IOSDNSConfig): string {
  const mark = (value: boolean) => value ? '✓' : '✗'
  return `${config.payload_scope} · ${config.dns_protocol}\nServerURL ${mark(config.include_server_url)} · Certificate ${mark(config.include_identity)}\nServerAddresses ${mark(config.server_addresses !== null)} · OnDemand ${mark(config.on_demand_action !== null)}\nSupplementalMatchDomains ${mark(config.supplemental_match_domains !== null)} · AllowFailover ${config.allow_failover === null ? '✗' : String(config.allow_failover)}`
}

export function dnsPreview(config: IOSDNSConfig, serverURL: string): string {
  const esc = (s: string) => s.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
  const pair = (key: string, value: string) => `<key>${key}</key>${value}`
  const string = (s: string) => `<string>${esc(s)}</string>`
  const array = (values: string[]) => `<array>${values.map(string).join('')}</array>`
  const dns = [pair('DNSProtocol', string(config.dns_protocol))]
  if (config.include_server_url) dns.push(pair('ServerURL', string(serverURL + (config.auth_mode === 'url_credential_v2' ? '/{device_id}/[REDACTED]' : ''))))
  if (config.server_addresses !== null) dns.push(pair('ServerAddresses', array(config.server_addresses)))
  if (config.include_identity) dns.push(pair('PayloadCertificateUUID', string('GENERATED-VIDI-IDENTITY-UUID')))
  if (config.supplemental_match_domains !== null) dns.push(pair('SupplementalMatchDomains', array(config.supplemental_match_domains)))
  if (config.allow_failover !== null) dns.push(pair('AllowFailover', `<${config.allow_failover}/>`))
  const rules = config.on_demand_action === null ? '' : `\n${pair('OnDemandRules', '<array><dict>' + pair('Action', string(config.on_demand_action)) + (config.url_string_probe ? pair('URLStringProbe', string(config.url_string_probe)) : '') + '</dict></array>')}`
  return `<dict>\n${pair('PayloadType', string('com.apple.dnsSettings.managed'))}\n<key>DNSSettings</key>\n<dict>\n${dns.join('\n')}\n</dict>${rules}\n</dict>`
}

export const dnsCopy = (locale: string) => locale === 'tr' ? {
  experimental: 'Eski / deneysel seçenekler: sertifika bağlantısı, sunucu adresleri ve koşulsuz Connect. DNS v2, URL kimlik bilgisi ve giriş portalı denetimi kullanır.',
  captive: 'Giriş portalı uyumluluğu (URLStringProbe)',
  action: 'Eylem', android: 'Android', ios: 'iPad / iPhone',
  title: 'iOS DNS yükü', platform: 'Cihaz türü', enroll: 'Cihaz kaydet', default: 'Varsayılan yapılandırma', custom: 'Özel', legacy: 'Eski token (Android / iOS)',
  customize: 'DNS yükünü özelleştir', reset: 'Varsayılana sıfırla', include: 'Dahil et', identity: 'Vidi kimliğini dahil et',
  scope: 'Yük kapsamı', protocol: 'DNS protokolü', preview: 'DNS plist önizlemesi',
  scopeHelp: 'System kapsamı tüm kayıt profiline uygulanır.',
  newer: 'AllowFailover, iOS / iPadOS 26 veya üstünü gerektirir. Kayıttan önce cihaz sürümü bilinmiyor.',
  urlHelp: 'Apple, HTTPS için ServerURL gerektirir. Çıkarmak deneyseldir; kurulum veya DNS çalışmayabilir.',
  identityHelp: 'DNS kimlik referansı iOS / iPadOS 16 veya üstünü gerektirir.',
  loading: 'Yapılandırma yükleniyor…', failed: 'DNS yapılandırması yüklenemedi veya doğrulanamadı.', retry: 'Yeniden dene',
  saved: 'Varsayılan kaydedildi. Yeni iOS tokenlarında hemen geçerli.', save: 'Varsayılanı kaydet', safe: 'Başlangıç varsayılanına sıfırla', active: 'Etkin varsayılan',
  help: 'Değişiklikler yalnızca yeni tokenları etkiler. Mevcut tokenlar ve cihazlar kendi yapılandırmalarını korur.',
  list: 'Virgülle ayrılmış liste', defaultHelp: 'Oluşturma anındaki varsayılan yapılandırma tokena kaydedilir.',
} : {
  experimental: 'Legacy / experimental: certificate linkage, server addresses, and catch-all Connect. DNS v2 uses URL credentials and a captive portal probe.',
  captive: 'Captive portal compatibility (URLStringProbe)',
  action: 'Action', android: 'Android', ios: 'iPad / iPhone', title: 'iOS DNS payload', platform: 'Device type', enroll: 'Enroll Device', default: 'Default configuration', custom: 'Custom', legacy: 'Legacy token (Android / iOS)',
  customize: 'Customize DNS payload', reset: 'Reset to default', include: 'Include', identity: 'Include Vidi identity',
  scope: 'Payload Scope', protocol: 'DNS Protocol', preview: 'DNS plist preview',
  scopeHelp: 'System scope applies to the entire enrollment profile.',
  newer: 'AllowFailover requires iOS / iPadOS 26 or later. Device version is unknown before enrollment.',
  urlHelp: 'Apple requires ServerURL for HTTPS. Omitting it is experimental; installation or DNS may fail.',
  identityHelp: 'The DNS identity reference requires iOS / iPadOS 16 or later.',
  loading: 'Loading configuration…', failed: 'Could not load or validate DNS configuration.', retry: 'Retry',
  saved: 'Default saved. It applies immediately to new iOS tokens.', save: 'Save default', safe: 'Reset to initial default', active: 'Active default',
  help: 'Changes affect new tokens only. Existing tokens and devices retain their configuration.',
  list: 'Comma-separated list', defaultHelp: 'The current default is saved into the token when it is created.',
}

export const dnsKeys = {addresses: "ServerAddresses", domains: "SupplementalMatchDomains", failover: "AllowFailover"}
