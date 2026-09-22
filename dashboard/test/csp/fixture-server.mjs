#!/usr/bin/env node
/**
 * Controlled upstream fixture for the CSP smoke harness.
 *
 * Runs inside an isolated test container on the harness Docker network and
 * answers as the `admin`, `core`, and `gstatic` upstreams. It never carries
 * production credentials and never talks to production services.
 *
 * API behaviour is controlled through /state/control.json (written by the
 * Playwright tests) and every request is appended to /state/requests.jsonl so
 * tests can prove what actually reached the server.
 */
import {appendFileSync, existsSync, readFileSync, statSync} from 'node:fs'
import {spawn} from 'node:child_process'
import {createServer} from 'node:http'
import {resolve, sep} from 'node:path'

const STATE = process.env.VIDI_CSP_STATE ?? '/state'
const SDK_ROOT = process.env.VIDI_CSP_SDK ?? '/fixture/sdk'
const ALLOWED_ORIGIN_PATTERN = /^https:\/\/(?:canonical|panel)\.test(?::\d+)?$/

function control() {
  try {
    const controlPath = resolve(STATE, 'control.json')
    if (!existsSync(controlPath)) return {}
    return JSON.parse(readFileSync(controlPath, 'utf8'))
  } catch {
    return {}
  }
}

function record(entry) {
  try {
    appendFileSync(resolve(STATE, 'requests.jsonl'), `${JSON.stringify({time: Date.now(), ...entry})}\n`)
  } catch {
    // A missing state directory must not take down the fixture.
  }
}

function writeJson(res, status, payload, headers = {}) {
  res.writeHead(status, {'Content-Type': 'application/json', ...headers})
  res.end(JSON.stringify(payload))
}

function applyCors(req, res) {
  const origin = req.headers.origin
  const allowed = typeof origin === 'string' && ALLOWED_ORIGIN_PATTERN.test(origin)
  if (allowed) {
    res.setHeader('Access-Control-Allow-Origin', origin)
    res.setHeader('Vary', 'Origin')
    res.setHeader('Access-Control-Expose-Headers', 'X-New-Token')
  }
  return allowed
}

function apiHandler(req, res) {
  applyCors(req, res)
  const url = new URL(req.url ?? '/', 'http://fixture')
  if (req.method === 'OPTIONS') {
    res.setHeader('Access-Control-Allow-Methods', 'GET,POST,PUT,DELETE,OPTIONS')
    res.setHeader('Access-Control-Allow-Headers', 'authorization,content-type,x-impersonate,idempotency-key')
    res.setHeader('Access-Control-Max-Age', '600')
    record({service: 'api', method: 'OPTIONS', path: url.pathname, origin: req.headers.origin ?? ''})
    res.writeHead(204)
    res.end()
    return
  }

  const chunks = []
  req.on('data', (chunk) => chunks.push(chunk))
  req.on('end', () => {
    const body = Buffer.concat(chunks).toString('utf8')
    const state = control()
    const operation = state.operations === 'on' ? JSON.parse(readFileSync(resolve(STATE, 'operations.json'), 'utf8')) : null
    record({
      service: 'api',
      method: req.method,
      path: url.pathname,
      origin: req.headers.origin ?? '',
      authorization: req.headers.authorization ? 'present' : 'absent',
      contentType: req.headers['content-type'] ?? '',
    })

    if (url.pathname === '/api/auth/login' && req.method === 'POST') {
      const mode = state.login ?? 'ok'
      if (mode === 'unauthorized') return writeJson(res, 401, {detail: 'invalid credentials'})
      if (mode === 'error') return writeJson(res, 503, {detail: 'unavailable'})
      const params = new URLSearchParams(body)
      if (params.get('username') !== 'teacher@test' || params.get('password') !== 'correct-password') {
        return writeJson(res, 401, {detail: 'invalid credentials'})
      }
      return writeJson(res, 200, {access_token: operation?.token ?? 'test-access-token', token_type: 'bearer'})
    }

    if (url.pathname === '/api/auth/me') {
      // Only these test-owned credentials stand in for Admin authentication.
      // Real Core still authenticates every operation/socket request itself.
      const identities = operation ? [
        {token: operation.token, id: operation.teacher, role: 'teacher'},
        {token: operation.rotatedToken, id: operation.teacher, role: 'teacher'},
        {token: operation.otherToken, id: operation.otherTeacher, role: 'teacher'},
        {token: operation.developerToken, id: operation.developer, role: 'dev'},
      ] : [{token: 'test-access-token', id: 'teacher-1', role: 'teacher'}]
      const identity = identities.find(item => req.headers.authorization === `Bearer ${item.token}`)
      if (!identity) return writeJson(res, 401, {detail: 'unauthorized'})
      return writeJson(res, 200, {
        data: {id: identity.id, name: 'Test', surname: 'Teacher', role: identity.role, is_active: true},
      })
    }

    if (url.pathname === '/api/auth/passkey/credentials') return writeJson(res, 200, {data: []})

    if (url.pathname === '/api/auth/fcm-token' && req.method === 'PUT') {
      if ((state.fcmToken ?? 'ok') === 'fail') return writeJson(res, 500, {detail: 'fcm unavailable'})
      return writeJson(res, 200, {data: {}})
    }
    if (url.pathname === '/api/auth/fcm-token' && req.method === 'DELETE') {
      return writeJson(res, 200, {data: {}})
    }

    return writeJson(res, 200, req.method === 'GET' ? {data: []} : {data: {}})
  })
}

function sdkHandler(req, res) {
  const url = new URL(req.url ?? '/', 'http://fixture')
  const state = control()
  if (!url.pathname.startsWith('/firebasejs/')) {
    res.writeHead(404)
    res.end()
    return
  }
  const full = resolve(SDK_ROOT, `.${url.pathname}`)
  if (!full.startsWith(`${SDK_ROOT}${sep}`)) {
    res.writeHead(404)
    res.end()
    return
  }
  if ((state.gstatic ?? 'ok') === 'fail') {
    record({service: 'gstatic', path: url.pathname, status: 503})
    res.writeHead(503, {'Content-Type': 'text/plain'})
    res.end('controlled gstatic failure')
    return
  }
  if (!existsSync(full) || !statSync(full).isFile()) {
    record({service: 'gstatic', path: url.pathname, status: 404})
    res.writeHead(404)
    res.end()
    return
  }
  const data = readFileSync(full)
  record({service: 'gstatic', path: url.pathname, status: 200, bytes: data.length})
  res.writeHead(200, {'Content-Type': 'application/javascript', 'Cache-Control': 'no-store'})
  res.end(data)
}

if (process.env.VIDI_BROWSER_DATABASE) {
  const core = spawn('/fixture/core-browser', ['-test.run=^TestDeviceOperationsBrowserFixture$', '-test.timeout=30m'], {stdio: 'inherit'})
  core.on('exit', code => process.exit(code || 1))
}
for (const port of process.env.VIDI_BROWSER_DATABASE ? [8000] : [8000, 8002]) {
  createServer(apiHandler).listen(port, '0.0.0.0')
}
createServer(sdkHandler).listen(9000, '0.0.0.0')
console.log('vidi-csp-fixture listening on 8000/8002 (api) and 9000 (sdk)')