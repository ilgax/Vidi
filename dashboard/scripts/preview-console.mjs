// Isolated, local-only UI sandbox. This server never proxies to the real API.
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath } from 'node:url'
import { randomUUID } from 'node:crypto'
import { existsSync, realpathSync } from 'node:fs'
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { deflateSync } from 'node:zlib'
import { blackboxPreview } from './preview-blackbox.mjs'

const root = fileURLToPath(new URL('..', import.meta.url))
const execFileAsync = promisify(execFile)
const localPython = fileURLToPath(new URL(process.platform === 'win32' ? '../../services/admin/.venv/Scripts/python.exe' : '../../services/admin/.venv/bin/python', import.meta.url))
const iconPython = process.env.VIDI_PREVIEW_PYTHON || (existsSync(localPython) ? localPython : 'python')
const iconScript = fileURLToPath(new URL('./preview-domain-icon.py', import.meta.url))
const iconCache = new Map()
let iconWorkers = 0
const iconQueue = []
async function previewIcon(domain) {
  if (!iconCache.has(domain)) iconCache.set(domain, (async () => {
    if (iconWorkers >= 4) await new Promise(resolve => iconQueue.push(resolve))
    else iconWorkers++
    try {
      const {stdout} = await execFileAsync(iconPython, [iconScript, domain], {windowsHide: true, timeout: 20_000, maxBuffer: 400_000})
      return JSON.parse(stdout)
    } catch { return null }
    finally { const next = iconQueue.shift(); if (next) next(); else iconWorkers-- }
  })())
  return iconCache.get(domain)
}
const previewClock = new Date(); previewClock.setHours(17, 30, 0, 0)
const now = previewClock.getTime()
const ago = minutes => new Date(Date.now() - minutes * 60_000).toISOString()
const students = ['Ada Yılmaz', 'Deniz Kaya', 'Elif Demir', 'Ege Arslan', 'Maya Aydın', 'Can Yıldız', 'Zeynep Koç', 'Atlas Şahin', 'Defne Aksoy', 'Eren Çelik', 'Selin Güneş', 'Ali Eren'].map((name, i) => ({ id: `student-${i + 1}`, name: name.split(' ')[0], surname: name.split(' ')[1], is_active: i !== 9, role: 'student' }))
const relayConfig = { fleet_enabled: false, endpoint: 'https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/', additional_excluded_domains: [] }
const relayOverrides = {}
const devices = students.flatMap((s, i) => Array.from({ length: i < 6 ? 2 : 1 }, (_, j) => ({ id: `device-${i + 1}-${j}`, student_id: s.id, name: j ? 'iPad · Classroom' : 'Galaxy Tab S9', platform: j ? 'ios' : 'android', udid: `sample-${i}-${j}`, enrollment_status: 'enrolled', management_status: i === 1 ? 'offline' : 'online', dns_status: i === 1 ? 'silent' : 'active', vpn_suspected: false, enrolled_at: ago(25_000), last_seen: ago(i + 1), last_management_checkin: ago(i + 1), last_dns_at: ago(i + 2), model: j ? 'iPad' : 'SM-X710', blocked_count: 23, last_ip_type: 'residential', last_asn: 'AS9121' })))
const groups = [{ id: 'group-1', name: 'Class 8A', member_ids: students.slice(0, 6).map(s => s.id) }, { id: 'group-2', name: 'Class 8B', member_ids: students.slice(6).map(s => s.id) }]
const incidents = ['vpn_offline', 'vpn_repeated_interruptions', 'android_user_switch'].map((type, i) => ({ id: `00000000-0000-4000-8000-00000000000${i}`, type, audience: 'teacher', component: 'device', severity: i === 0 ? 'critical' : 'warning', state: 'active', student_id: students[i].id, device_id: devices[i * 2].id, student_name: `${students[i].name} ${students[i].surname}`, device_name: devices[i * 2].name, first_seen_at: ago(18 + i * 24), last_seen_at: ago(i + 1), resolved_at: null, healthy_since: null, acknowledged: false, requires_attention: true, suppressed: false, suppression_reason: '', occurrence_count: i + 1, recovery_count: 0, affected_count: 0, impacted: true, root_id: null, version: 1 }))
const domains = ['classroom.google.com', 'youtube.com', 'khanacademy.org', 'wikipedia.org', 'tiktok.com', 'docs.google.com']
const logs = Array.from({ length: 36 }, (_, i) => ({ id: 1000 - i, device_id: devices[i % devices.length].id, domain: domains[i % domains.length], queried_at: ago(i / 4), blocked: i % 6 === 1 || i % 6 === 4, block_reason: 'category', block_categories: i % 6 === 4 ? ['tiktok'] : ['facebook'] }))
const initialDNS = {payload_scope: 'System', dns_protocol: 'HTTPS', include_server_url: true, server_addresses: ['192.0.2.10'], include_identity: true, on_demand_action: 'Connect', supplemental_match_domains: null, allow_failover: null}
let runtimeDNS = structuredClone(initialDNS)
const dnsURL = 'https://mdm.example.test/dns-query'
const tokens = students.slice(0, 5).map((s, i) => ({ id: `token-${i}`, student_id: s.id, token: `VIDI-DEMO-${1024 + i}`, used_at: i === 2 ? ago(5) : null, device_id: i === 2 ? devices[0].id : null, created_at: ago(10), expires_at: new Date(now + (i === 3 ? -1 : 1) * 86_400_000).toISOString() }))
const categories = ['facebook', 'tiktok', 'twitter', 'gambling', 'porn', 'malware'].map((id, i) => ({ id, group: i < 3 ? 'Social' : i < 5 ? 'Content' : 'Security', global_mode: 'on', student_mode: 'inherit', effective_mode: 'on', dataset: { version: '2026.09', revision: 'sample-preview', url: '', sha256: '', domain_count: [4830, 218, 327, 14600, 58400, 98120][i], license: 'Sample' } }))
const blocks = [{ id: 'block-1', domain: 'example-game.test', action: 'block', student_id: null, created_at: ago(1400) }]
let maintenance = false
const schedules = [{ id: 'schedule-1', student_id: 'student-1', days_of_week: [1,2,3,4,5], start_time: '08:00:00', end_time: '16:00:00' }]
const vpnRequests = {}
const branding = { home_image_url: null, lock_image_url: null, app_block_image_url: null, launcher_icon: null }
const brandingImages = {}

// A 480x270 gradient PNG standing in for a phone-uploaded video thumbnail.
function previewThumbnail(seed) {
  const width = 480, height = 270
  const rows = Buffer.alloc((width * 3 + 1) * height)
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    const at = y * (width * 3 + 1) + 1 + x * 3
    rows[at] = (x / 2 + seed * 70) % 256; rows[at + 1] = (y + seed * 40) % 256; rows[at + 2] = 160
  }
  const crcTable = Array.from({length: 256}, (_, n) => { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; return c >>> 0 })
  const crc = buf => { let c = 0xffffffff; for (const b of buf) c = crcTable[(c ^ b) & 255] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0 }
  const chunk = (type, data) => { const head = Buffer.alloc(8); head.writeUInt32BE(data.length); head.write(type, 4); const tail = Buffer.alloc(4); tail.writeUInt32BE(crc(Buffer.concat([head.subarray(4), data]))); return Buffer.concat([head, data, tail]) }
  const header = Buffer.alloc(13); header.writeUInt32BE(width); header.writeUInt32BE(height, 4); header[8] = 8; header[9] = 2
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', header), chunk('IDAT', deflateSync(rows)), chunk('IEND', Buffer.alloc(0))])
}
const previewThumbnails = [0, 1, 2].map(previewThumbnail)

function dnsStats(window) {
  const days = window === '7d' || window === '30d'
  const dayCount = window === '30d' ? 30 : 7
  const size = days ? dayCount : new Date(now).getHours() + 1
  const interval = days ? 86_400_000 : 3_600_000
  const end = new Date(now)
  end.setMinutes(0, 0, 0)
  const activity = Array.from({ length: size }, (_, i) => {
    const allowed = Math.round(680 + Math.sin(i * 1.8) * 210 + Math.sin(i * .5) * 320 + (i > 8 && i < 18 ? 500 : 0)) * (days ? 18 : 1)
    const blocked = Math.round(allowed * (.065 + (i % 4) * .018))
    return { start: new Date(end.getTime() - (size - 1 - i) * interval).toISOString(), allowed, blocked, total: allowed + blocked }
  })
  const blocked = activity.reduce((n, p) => n + p.blocked, 0)
  return { total: activity.reduce((n, p) => n + p.total, 0), blocked, top_domains: domains.map((domain, i) => ({ domain, count: (4820 - i * 710) * (days ? dayCount : 1), blocked_count: i === 1 ? Math.round(blocked * .52) : i === 4 ? Math.round(blocked * .28) : 0 })), chart: { window: days ? window : 'today', timezone: 'Europe/Istanbul', range_start: activity[0].start, range_end: new Date(end.getTime() + interval).toISOString(), generated_at: new Date(now).toISOString(), through_log_id: 1000, granularity: days ? 'day' : 'hour', activity, breakdown: [{ kind: 'category', category_id: 'facebook', count: Math.round(blocked * .52) }, { kind: 'category', category_id: 'tiktok', count: Math.round(blocked * .28) }, { kind: 'manual', count: blocked - Math.round(blocked * .52) - Math.round(blocked * .28) }] } }
}

async function api(req, res) {
  const url = new URL(req.url, 'http://localhost')
  const path = url.pathname.replace(/^\/api/, '')
  const send = (data, status = 200) => { res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' }); res.end(JSON.stringify({ data })) }
  const brandingImage = path.match(/^\/(?:teacher\/branding|preview-branding)\/(home-image|lock-image|app-block-image)$/)
  if (brandingImage) {
    const kind = brandingImage[1]
    const field = kind.replaceAll('-', '_') + '_url'
    if (path.startsWith('/preview-branding/')) {
      const image = brandingImages[kind]
      if (!image) { res.writeHead(404); res.end(); return }
      res.writeHead(200, { 'Content-Type': image.type, 'Cache-Control': 'no-store' }); res.end(image.bytes); return
    }
    if (req.method === 'POST') {
      const chunks = []
      for await (const chunk of req) chunks.push(chunk)
      const raw = Buffer.concat(chunks)
      const boundary = Buffer.from('\r\n--' + String(req.headers['content-type']).split('boundary=')[1])
      const headerEnd = raw.indexOf('\r\n\r\n')
      const type = /content-type:\s*([^\r\n]+)/i.exec(raw.subarray(0, headerEnd).toString())?.[1] ?? 'application/octet-stream'
      if (!type.startsWith('image/') || type.includes('svg')) return send(null, 400)
      brandingImages[kind] = { type, bytes: raw.subarray(headerEnd + 4, raw.indexOf(boundary, headerEnd)) }
      branding[field] = `/api/preview-branding/${kind}?v=${Date.now()}`
    } else if (req.method === 'DELETE') { delete brandingImages[kind]; branding[field] = null }
    return send(branding)
  }
  let body = {}
  if (req.method !== 'GET') {
    let raw = ''
    for await (const chunk of req) raw += chunk
    try { body = JSON.parse(raw || '{}') } catch { body = Object.fromEntries(new URLSearchParams(raw)) }
  }
  const dev = req.headers.authorization?.includes('preview-dev')
  if (path.startsWith('/dev/blackbox') && (!dev || req.headers['x-impersonate'])) return send({}, 403)
  if (blackboxPreview(path, url, send, ago)) return
  if (path === '/teacher/domain-icon') {
    const domain = url.searchParams.get('domain')
    if (!domains.includes(domain)) return send({}, 404)
    const icon = await previewIcon(domain)
    res.writeHead(icon ? 200 : 204, {'Content-Type': icon?.type || 'image/png', 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff'})
    res.end(icon ? Buffer.from(icon.data, 'base64') : undefined)
    return
  }
  if (path === '/auth/login') { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify({ access_token: 'vidi-ui-preview-teacher' })); return }
  if (path === '/auth/me') return send({ id: 'preview-user', name: 'Alex', surname: 'Morgan', role: dev ? 'dev' : 'teacher', is_active: true })
  if (path === '/auth/passkey/credentials') return send([{ id: 'sample-passkey', name: 'Classroom laptop', created_at: ago(2000), last_used_at: ago(20), transports: ['internal'], device_type: 'single_device' }])
  if (path === '/dev/teachers') return send([{ id: 'sample-teacher', name: 'Alex', surname: 'Morgan', student_count: 12, is_active: true, role: 'teacher', created_at: ago(20000) }])
  if (path === '/teacher/branding') return send(branding)
  if (path === '/teacher/branding/launcher-icon') { branding.launcher_icon = body.key ?? null; return send(branding) }
  if (path === '/teacher/maintenance') { if (req.method === 'POST') maintenance = body.enabled; return send({ enabled: maintenance }) }
  if (path === '/teacher/students') { if (req.method === 'POST') students.push({ ...body, id: randomUUID(), is_active: true }); return send(students) }
  if (path.startsWith('/teacher/students/')) {
    const id = path.split('/').at(-1)
    if (req.method === 'DELETE') { const i = students.findIndex(s => s.id === id); if (i >= 0) students.splice(i, 1); return send({}) }
    return send(students.find(s => s.id === id))
  }
  if (path === '/teacher/student-groups') { if (req.method === 'POST') { const group = { ...body, id: randomUUID(), member_ids: [] }; groups.push(group); return send(group) } return send(groups) }
  if (path.startsWith('/teacher/student-groups/')) { const group = groups.find(g => g.id === path.split('/')[3]); if (!group) return send({}, 404); if (req.method === 'DELETE') groups.splice(groups.indexOf(group), 1); else Object.assign(group, body.student_ids ? { member_ids: body.student_ids } : body); return send(group) }
  if (/^\/teacher\/devices\/[^/]+\/vpn-recovery$/.test(path)) {
    const id = path.split('/')[3]
    if (req.method === 'POST') { const request = { id: randomUUID(), device_id: id, requested_at: ago(0), expires_at: new Date(Date.now() + 300000).toISOString(), status: 'requested', completed_at: null }; vpnRequests[id] = [request]; return send(request) }
    return send(vpnRequests[id] || [])
  }
  if (/^\/teacher\/devices\/[^/]+$/.test(path)) { const device = devices.find(d => d.id === path.split('/')[3]); if (req.method === 'DELETE' && device) device.enrollment_status = 'removed'; return send(device) }
  if (path === '/teacher/browsing-activities') return send({ items: [], has_more: false })
  if (path === '/teacher/schedules') { if (req.method === 'POST') schedules.push({ ...body, id: randomUUID() }); return send(schedules) }
  if (path.startsWith('/teacher/schedules/')) { const i = schedules.findIndex(s => s.id === path.split('/')[3]); if (req.method === 'DELETE' && i >= 0) schedules.splice(i, 1); return send({}) }
  if (path.startsWith('/teacher/incidents/mutes/')) return send({})
  if (/^\/teacher\/tokens\/[^/]+/.test(path)) { const token = tokens.find(t => t.id === path.split('/')[3]); if (req.method === 'DELETE' && token) tokens.splice(tokens.indexOf(token), 1); return send(token) }
  if (path.startsWith('/teacher/blocks/')) { const i = blocks.findIndex(b => b.id === path.split('/')[3]); if (req.method === 'DELETE' && i >= 0) blocks.splice(i, 1); return send({}) }
  if (path === '/teacher/overview/screen-time') {
    const window = url.searchParams.get('window') === '30d' ? '30d' : url.searchParams.get('window') === '7d' ? '7d' : 'today'
    const factor = window === '30d' ? 1.9 : window === '7d' ? 1.35 : 1
    const categories = [
      {id: 'games', minutes: 12},
      {id: 'audio', minutes: 97},
      {id: 'video', minutes: 46},
      {id: 'social', minutes: 31},
      {id: 'productivity', minutes: 62},
      {id: 'other', minutes: 21},
    ].map(category => ({...category, average_ms: Math.round(category.minutes * factor) * 60000}))
    const total = categories.reduce((sum, category) => sum + category.average_ms, 0)
    return send({
      window, timezone: 'Europe/Istanbul', generated_at: new Date().toISOString(),
      average_ms: total, coverage: {reporting_students: 9, total_students: 12, eligible_devices: 14}, pending_requests: 0,
      categories: categories.map(category => ({id: category.id, average_ms: category.average_ms, share: category.average_ms / total})),
    })
  }
  if (path === '/teacher/overview/usage-refresh' && req.method === 'POST') return send({requested: 0, pending: 0, failed: 0})
  if (path.endsWith('/screen-time') && url.searchParams.has('window')) {
    const days = url.searchParams.get('window') === '30d' ? 30 : url.searchParams.get('window') === '7d' ? 7 : 1
    return send({snapshots: Array.from({length: days}, (_, day) => {
      const factor = day === 0 ? 1 : 0.65 + (day % 5) * 0.12
      const minutes = [97, 62, 31, 46, 21].map(value => Math.round(value * factor))
      const date = new Date(Date.now() - day * 86400000)
      return {captured_at: date.toISOString(), total_foreground_ms: minutes.reduce((a, b) => a + b, 0) * 60000,
        entries: minutes.map((value, i) => ({package_name: `preview.app.${i}`, app_category: [1, 7, 4, 2, null][i], foreground_ms: value * 60000}))}
    })})
  }
  if (path.endsWith('/screen-time')) return send({
    pending_request: null, latest_result: { status: 'completed' },
    snapshot: {
      request_id: 'preview-screen-time', captured_at: ago(1), completed_at: ago(1), device_timezone: 'Europe/Istanbul',
      total_foreground_ms: 257 * 60_000,
      entries: [
        { package_name: 'com.spotify.music', app_label: 'Spotify', app_category: 1, foreground_ms: 97 * 60_000 },
        { package_name: 'com.google.android.apps.docs.editors.docs', app_label: 'Google Docs', app_category: 7, foreground_ms: 62 * 60_000 },
        { package_name: 'com.discord', app_label: 'Discord', app_category: 4, foreground_ms: 31 * 60_000 },
        { package_name: 'com.google.android.youtube', app_label: 'YouTube', app_category: 2, foreground_ms: 46 * 60_000 },
        { package_name: 'com.android.chrome', app_label: 'Chrome', foreground_ms: 21 * 60_000 },
      ],
    },
  })
  if (path.endsWith('/user-switches')) return send({ items: [], next_cursor: null })
  if (path.endsWith('/ios/apps')) return send({ items: [] })
  if (path.endsWith('/protection')) {
    const offline = path.includes('device-2-')
    return send({classification: offline ? 'offline' : 'healthy', state: offline ? 'unavailable' : 'active', checks: ['management', 'restrictions', 'dns', 'network'].map(name => ({name, state: offline ? 'unavailable' : 'active'})), can_retry: true, can_relaunch: false, can_retry_dns: false, can_repair_profile: false})
  }
  if (path.endsWith('/apps-summary')) return send({count: 74, refreshed_at: ago(2)})
  if (path.endsWith('/apps/history')) {
    const events = [
      {id: 5, app_id: 'com.roblox.client', name: 'Roblox', event: 'installed', occurred_at: ago(95), detected_at: ago(80), window_start: ago(110)},
      {id: 4, app_id: 'com.zhiliaoapp.musically', name: 'TikTok', event: 'removed', occurred_at: null, detected_at: ago(80), window_start: ago(110)},
      {id: 3, app_id: 'org.khanacademy.android', name: 'Khan Academy', event: 'installed', occurred_at: null, detected_at: ago(26 * 60), window_start: ago(50 * 60)},
      {id: 2, app_id: 'com.discord', name: 'Discord', event: 'installed', occurred_at: ago(3 * 24 * 60), detected_at: ago(3 * 24 * 60 - 10), window_start: ago(3 * 24 * 60 + 15)},
    ]
    res.writeHead(200, {'Content-Type': 'application/json', 'Cache-Control': 'no-store'})
    return res.end(JSON.stringify({data: events, meta: {next_before: null, last_snapshot_at: ago(80)}}))
  }
  if (path === '/teacher/app-blocking') return send({apps: [{package_name: 'com.google.android.youtube', app_label: 'YouTube', observed: true, rules: {}}, {package_name: 'com.android.chrome', app_label: 'Chrome', observed: true, rules: {}}]})
  if (path === '/teacher/activity/network-summary') return send({totals: {uploaded: 12300, downloaded: 34500}, series: [{start: ago(30), bytes: 25000}, {start: ago(15), bytes: 12000}], destinations: [{name: 'youtube.com', uploaded: 12300, downloaded: 34500, connections: 12, blocked: 0}]})
  if (path === '/teacher/activity' || path === '/teacher/activity/recent') {
    const device = devices.find(d => d.id === url.searchParams.get('device_id')) || devices[0]
    const student = students.find(s => s.id === device.student_id)
    let items = ['Physics lecture', 'youtube.com', 'Discord', 'wikipedia.org', 'Music lesson'].map((title, i) => ({key: `event-${i}`, title, timestamp: ago(3+i*4), type: ['media', 'network', 'blocked', 'network', 'media'][i], target: ['media', 'network', 'blocks', 'network', 'media'][i], subtitle: i === 0 ? 'YouTube' : null, device_id: device.id, device_name: device.name, student_id: student.id, student_name: `${student.name} ${student.surname}`, uploaded: 0, downloaded: 0, connections: 1}))
    const kind = url.searchParams.get('kind')
    if (kind === 'network') items = items.filter(i => i.type === 'network')
    if (kind === 'blocks') items = items.filter(i => i.type === 'blocked')
    return send({items, next_cursor: null})
  }
  const asset = path.match(/^\/teacher\/media-assets\/[^/]+\/([0-9a-f])\1{63}$/)
  if (asset && dev && '123'.includes(asset[1])) {
    res.writeHead(200, {'Content-Type': 'image/png', 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff'})
    res.end(previewThumbnails[Number(asset[1]) - 1])
    return
  }
  if (path === '/teacher/media-activities') {
    const device = devices.find(d => d.id === url.searchParams.get('device_id')) || devices[0]
    const media = [
      ['com.google.android.youtube', 'YouTube', 'gaming', 93, 41], ['com.google.android.youtube', 'YouTube', 'education', 81, 26],
      ['com.spotify.music', 'Spotify', 'music', null, 18], ['com.google.android.youtube', 'YouTube', 'social', 42, 9],
      ['com.android.chrome', 'Chrome', 'other', null, 4],
    ].map(([package_name, app_name, category, category_confidence, minutes], i) => ({
      id: `media-${i}`, client_activity_id: `media-client-${i}`, device_id: device.id, package_name, app_name, subtitle: null,
      // Titles and artwork reach only the dev account.
      ...(dev && app_name === 'YouTube' ? {title: ['Minecraft hardcore day 100', 'Why the Roman Empire fell, explained', 'Trying the viral 24 hour challenge'][Math.min(i, 2)], creator: ['SomeGamer', 'History Explained', 'Vlog Channel'][Math.min(i, 2)], artwork_sha256: String(Math.min(i, 2) + 1).repeat(64)} : {title: null, creator: null}),
      category, category_confidence, media_duration_ms: null, first_started_at: ago(10 + i * 50 + minutes), last_ended_at: ago(10 + i * 50), observed_playing_ms: minutes * 60_000, playing_ms: minutes * 60_000,
    }))
    const apps = ['YouTube', 'Spotify', 'Chrome', 'Vivaldi'].map((app_name, i) => ({package_name: ['com.google.android.youtube', 'com.spotify.music', 'com.android.chrome', 'com.vivaldi.browser'][i], app_name, playing_ms: [1853, 444, 63, 7][i] * 60_000}))
    return send({items: media, next_cursor: null, summary: {total_playing_ms: apps.reduce((sum, app) => sum + app.playing_ms, 0), apps}})
  }
  if (path === '/teacher/browsing-activities') return send({items: [], next_cursor: null})
  if (path === '/teacher/devices') return send(devices)
  if (path === '/teacher/dns-stats') return send(dnsStats(url.searchParams.get('window')))
  if (path === '/teacher/dns-logs') return send({ items: logs.filter(log => !url.searchParams.get('student_id') || devices.find(d => d.id === log.device_id)?.student_id === url.searchParams.get('student_id')) })
  if (path === '/teacher/incidents/counts') return send({ teacher: incidents.filter(i => !i.acknowledged).length, dev: 0 })
  if (path === '/teacher/incidents/locale') return send({})
  if (path === '/teacher/incidents/catalog') return send(incidents.map(i => ({ type: i.type, audience: 'teacher', severity: i.severity, configurable: true, warning_after: 60, attention_after: 300, repeat_threshold: 4 })))
  if (path.startsWith('/teacher/incidents/preferences/')) return send({ visible: true, warning_attention: true, grace_seconds: 60, attention_seconds: 300, repeat_threshold: 4 })
  if (path === '/teacher/incidents' || path === '/teacher/system-incidents') {
    let items = path.includes('system-') ? [] : [...incidents]
    for (const key of ['student_id', 'device_id', 'severity', 'type', 'state', 'acknowledged']) { const value = url.searchParams.get(key); if (value) items = items.filter(i => String(i[key]) === value) }
    const search = url.searchParams.get('search')?.toLowerCase()
    if (search) items = items.filter(i => `${i.type} ${i.student_name} ${i.device_name}`.toLowerCase().includes(search))
    return send({ items: items.slice(0, Number(url.searchParams.get('limit') || 50)), has_more: false })
  }
  if (path.startsWith('/teacher/incidents/')) {
    const incident = incidents.find(i => i.id === path.split('/')[3])
    if (!incident) return send({}, 404)
    if (path.endsWith('/acknowledge')) { incident.acknowledged = true; incident.version++; return send({}) }
    return send({ incident, events: [{ id: 1, kind: 'detected', occurred_at: incident.first_seen_at, details: {} }, { id: 2, kind: 'state_changed', occurred_at: incident.last_seen_at, details: {} }], affected: [], has_more_events: false, has_more_affected: false })
  }
  if (path === '/dev/operations') return send({origin: null})
  if (path === '/dev/ios-dns-config' || path === '/teacher/ios-dns-config') {
    if (req.method === 'PUT') runtimeDNS = structuredClone(body)
    return send({config: runtimeDNS, safe_default: initialDNS, managed_server_url: dnsURL, preview: ''})
  }
  if (path.startsWith('/teacher/tokens/')) {
    const token = tokens.find(token => token.id === path.split('/').at(-1))
    return token ? send(token) : send({detail: 'Token not found'}, 404)
  }
  if (path === '/teacher/tokens') { if (req.method === 'POST') { const selectedDNS = body.ios_dns_config || runtimeDNS; const token = { target_platform: body.target_platform, ios_dns_source: body.target_platform === 'ios' ? (body.ios_dns_config ? 'custom' : 'default') : null, ios_dns_config: body.target_platform === 'ios' ? {...structuredClone(selectedDNS), server_url: selectedDNS.include_server_url ? dnsURL : null} : null, id: randomUUID(), token: 'VIDI-DEMO-NEW', student_id: body.student_id, used_at: null, device_id: null, created_at: ago(0), expires_at: new Date(Date.now() + 900_000).toISOString() }; tokens.unshift(token); return send(token) } return send(tokens) }
  if (path === '/teacher/blocks') { if (req.method === 'POST') blocks.push({ ...body, id: randomUUID(), created_at: ago(0) }); return send(blocks) }
  if (path === '/teacher/categories') return send(categories)
  if (path.startsWith('/teacher/categories/')) { const c = categories.find(c => c.id === path.split('/').at(-1)); if (c) { if (body.student_id) c.student_mode = body.mode; else c.global_mode = body.mode; c.effective_mode = c.student_mode === 'inherit' ? c.global_mode : c.student_mode } return send(c) }
  if (path === '/teacher/schedules' || path === '/teacher/alerts') return send([])
  if (path === '/teacher/relay/config') { if (req.method === 'PUT') Object.assign(relayConfig, body); return send(relayConfig) }
  if (/^\/teacher\/devices\/[^/]+\/relay$/.test(path)) {
    const device = path.split('/')[3]
    if (req.method === 'PUT') relayOverrides[device] = body.override
    const override = relayOverrides[device] ?? 'inherit'
    const enabled = override === 'enabled' || (override === 'inherit' && relayConfig.fleet_enabled)
    return send({ desired: { mode: override === 'disabled' ? 'disabled_by_override' : enabled ? 'strict' : 'disabled_by_fleet', override }, profile_state: enabled ? 'current' : 'missing', authentication: 'dedicated_pkcs12', health: enabled ? 'healthy' : override === 'disabled' ? 'disabled_by_override' : 'disabled_by_fleet', last_authenticated_at: enabled ? ago(3) : null, policy_state: 'healthy' })
  }
  if (/^\/teacher\/devices\/[^/]+\/network-activity$/.test(path)) return send({ source: 'relay', window_hours: 24, truncated: false, buckets: ['youtube.com', 'wikipedia.org', 'khanacademy.org'].flatMap((hostname, i) => [1, 3, 6].map(h => ({ start: new Date(Date.now() - h * 3600_000).toISOString(), hostname, ip: '', transport: 'tcp', decision: 'allow', connections: 4 + i, blocked: i === 0 ? 1 : 0, uploaded: 40_000 * (i + 1), downloaded: 900_000 * (3 - i), flow_milliseconds: 60_000 }))) })
  // Unsupported actions fail visibly; they never reach a real service.
  return send({ detail: 'This action is not available in the local UI preview.' }, 501)
}

const server = await createServer({
  root, configFile: false, envDir: false, envPrefix: '__VIDI_UI_PREVIEW_DISABLED__',
  plugins: [vue(), tailwindcss(), {
    name: 'local-console-preview',
    configureServer(server) { server.httpServer?.on('upgrade', (req, socket) => { if (req.url?.startsWith('/api/ws')) socket.end('HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\n\r\n') }); server.middlewares.use('/api', (req, res) => { void api(req, res).catch(error => { res.writeHead(500); res.end(JSON.stringify({ detail: String(error) })) }) }) },
    transformIndexHtml() { return [
      { tag: 'script', injectTo: 'head-prepend', children: `const previewRole = new URLSearchParams(location.search).get('role'); if (previewRole || (location.pathname !== '/login' && !localStorage.getItem('token'))) localStorage.setItem('token', 'vidi-ui-preview-' + (previewRole === 'dev' ? 'dev' : 'teacher')); if (!localStorage.getItem('theme')) localStorage.setItem('theme', 'light');` },
      { tag: 'div', injectTo: 'body', attrs: { style: 'position:fixed;bottom:8px;right:8px;z-index:100;background:#203629;color:#d7e8d9;font:10px system-ui;padding:5px 9px;border-radius:4px;pointer-events:none' }, children: 'Sample data · Local UI preview' },
    ] },
  }],
  server: { host: '127.0.0.1', port: 5178, strictPort: true, proxy: {}, fs: { allow: [root, realpathSync(new URL('../node_modules', import.meta.url))] } },
})
await server.listen()
console.log('Vidi UI preview: http://127.0.0.1:5178 — sample data, no real API connections.')
