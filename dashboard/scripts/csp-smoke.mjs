#!/usr/bin/env node
/**
 * Rendered-proxy CSP smoke harness.
 *
 * Builds a synthetic two-origin dashboard bundle, serves it through the real
 * production Nginx template (the repository's pinned 1.27.5 image), wires the
 * pinned Firebase compat SDK bytes into a controlled local upstream, and runs
 * the Playwright browser checks against it. Every container, network, and
 * certificate is test-owned and removed on exit.
 *
 * This is intentionally separate from `npm run build`: it must never overwrite
 * the real configured dashboard/dist artifact.
 */
import {spawn, spawnSync} from 'node:child_process'
import {createHash, randomBytes} from 'node:crypto'
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  renameSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs'
import net from 'node:net'
import {tmpdir} from 'node:os'
import {dirname, join, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'

const dashboardRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const repoRoot = resolve(dashboardRoot, '..')
const npx = process.platform === 'win32' ? 'npx.cmd' : 'npx'

const CANONICAL_HOST = 'canonical.test'
const PANEL_HOST = 'panel.test'
const MDM_HOST = 'mdm.test'
const DNS_HOST = 'dns.test'
const NGINX_IMAGE = 'nginxinc/nginx-unprivileged:1.27.5-alpine'
const FIXTURE_IMAGE = 'node:24-alpine'
const SDK_VERSION = '12.11.0'
const SDK_FILES = {
  'firebase-app-compat.js': '26c9195b04a9c45fcd8c6fd6488033f70cd2fbfbf2345c2300410c2143035a4b',
  'firebase-messaging-compat.js': '4e7f80045011c517fb60de26a1bdd2e163ed885266282f561bfc01c473fc99e1',
}
const SDK_CACHE = resolve(dashboardRoot, 'test/csp/.cache')
const OLD_META =
  "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self' wss:;\" />"

function parseArgs() {
  const options = {mutation: '', grep: '', project: '', operations: false}
  for (const arg of process.argv.slice(2)) {
    if (arg === '--operations') options.operations = true
    else if (arg.startsWith('--mutation=')) options.mutation = arg.slice('--mutation='.length)
    else if (arg.startsWith('--grep=')) options.grep = arg.slice('--grep='.length)
    else if (arg.startsWith('--project=')) options.project = arg.slice('--project='.length)
    else throw new Error(`Unknown argument: ${arg}`)
  }
  return options
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, {encoding: 'utf8', ...options})
  if (result.status !== 0) {
    const detail = (result.stderr || result.stdout || '').trim()
    throw new Error(`${command} ${args.join(' ')} failed${detail ? `: ${detail}` : ''}`)
  }
  return (result.stdout || '').trim()
}

function sha256(file) {
  return createHash('sha256').update(readFileSync(file)).digest('hex')
}

// The harness may run under a restrictive umask; the unprivileged Nginx
// container (uid 101) must still traverse and read its test-owned mounts.
function makeReadable(target) {
  if (statSync(target).isDirectory()) {
    chmodSync(target, 0o755)
    for (const entry of readdirSync(target)) makeReadable(join(target, entry))
  } else {
    chmodSync(target, 0o644)
  }
}

function assertPrerequisites() {
  for (const [tool, args] of [
    ['docker', ['--version']],
    ['openssl', ['version']],
    ['curl', ['--version']],
  ]) {
    const probe = spawnSync(tool, args, {encoding: 'utf8'})
    if (probe.error || probe.status !== 0) {
      throw new Error(`BLOCKED: required tool '${tool}' is unavailable`)
    }
  }
  const info = spawnSync('docker', ['info', '--format', '{{.ServerVersion}}'], {encoding: 'utf8'})
  if (info.status !== 0) {
    throw new Error('BLOCKED: Docker daemon is not reachable')
  }
}

function freePort() {
  return new Promise((resolvePromise, rejectPromise) => {
    const server = net.createServer()
    server.once('error', rejectPromise)
    server.listen(0, '127.0.0.1', () => {
      const {port} = server.address()
      server.close(() => resolvePromise(port))
    })
  })
}

/**
 * Test-owned HTTPS CONNECT proxy. The browser reaches every test hostname
 * through it, so no privileged port or host resolver/DNS mutation is needed.
 * Only test hostnames are routed to the harness containers; every other
 * destination (including Firebase's googleapis endpoints) is refused so the
 * tests never depend on or touch public infrastructure.
 */
function startConnectProxy(routes) {
  const server = net.createServer((client) => {
    let buffer = Buffer.alloc(0)
    const onData = (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      const headerEnd = buffer.indexOf('\r\n\r\n')
      if (headerEnd === -1) return
      client.removeListener('data', onData)
      const requestLine = buffer.subarray(0, headerEnd).toString('latin1').split('\r\n')[0]
      const [method, target] = requestLine.split(' ')
      if (method !== 'CONNECT' || !target) {
        client.end('HTTP/1.1 405 Method Not Allowed\r\n\r\n')
        return
      }
      const separator = target.lastIndexOf(':')
      const host = separator === -1 ? target : target.slice(0, separator)
      const destination = routes(host)
      if (!destination) {
        client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n')
        return
      }
      const upstream = net.connect(destination.port, destination.host)
      upstream.on('connect', () => {
        client.write('HTTP/1.1 200 Connection Established\r\n\r\n')
        const rest = buffer.subarray(headerEnd + 4)
        if (rest.length) upstream.write(rest)
        client.pipe(upstream)
        upstream.pipe(client)
      })
      upstream.on('error', () => client.destroy())
      client.on('error', () => upstream.destroy())
    }
    client.on('data', onData)
    client.on('error', () => {})
  })
  return new Promise((resolvePromise, rejectPromise) => {
    server.once('error', rejectPromise)
    server.listen(0, '127.0.0.1', () => resolvePromise(server))
  })
}

function ensureSdkCache() {
  const cacheDir = join(SDK_CACHE, `firebasejs/${SDK_VERSION}`)
  mkdirSync(cacheDir, {recursive: true})
  for (const [name, expected] of Object.entries(SDK_FILES)) {
    const destination = join(cacheDir, name)
    if (existsSync(destination) && sha256(destination) === expected) continue
    const url = `https://www.gstatic.com/firebasejs/${SDK_VERSION}/${name}`
    const temporary = `${destination}.download`
    rmSync(temporary, {force: true})
    const download = spawnSync(
      'curl',
      ['--fail', '--silent', '--show-error', '--location', '--max-time', '60', '--output', temporary, url],
      {encoding: 'utf8'},
    )
    if (download.status !== 0 || !existsSync(temporary)) {
      throw new Error(
        `BLOCKED: could not fetch the pinned Firebase SDK ${url}; ` +
          'cache it under dashboard/test/csp/.cache or provide network access',
      )
    }
    const actual = sha256(temporary)
    if (actual !== expected) {
      rmSync(temporary, {force: true})
      throw new Error(
        `The pinned Firebase SDK bytes changed for ${url}: expected ${expected}, got ${actual}. ` +
          'Review the worker and proxy allowance before updating the test cache.',
      )
    }
    renameSync(temporary, destination)
  }
  makeReadable(SDK_CACHE)
  return SDK_CACHE
}

function generateCertificates(tlsDir) {
  const key = join(tlsDir, 'privkey.pem')
  const cert = join(tlsDir, 'fullchain.pem')
  run('openssl', [
    'req', '-x509', '-newkey', 'rsa:2048', '-nodes',
    '-keyout', key, '-out', cert, '-days', '2',
    '-subj', `/CN=${CANONICAL_HOST}`,
    '-addext',
    `subjectAltName=DNS:${CANONICAL_HOST},DNS:${PANEL_HOST},DNS:${MDM_HOST},DNS:${DNS_HOST},DNS:www.gstatic.com,DNS:localhost,IP:127.0.0.1`,
  ])
  // The production template reads the MDM client CA from this exact path; the
  // MDM route is never exercised, but the server block must still parse.
  writeFileSync(join(tlsDir, 'vidi_ca.crt'), readFileSync(cert))
  // The unprivileged Nginx image runs as uid 101 and must traverse/read the
  // test-owned mount points.
  chmodSync(tlsDir, 0o755)
  chmodSync(cert, 0o644)
  chmodSync(key, 0o644)
  chmodSync(join(tlsDir, 'vidi_ca.crt'), 0o644)
  return {key, cert}
}

function buildDashboard(distDir, mutation, origins) {
  const env = {
    ...process.env,
    VITE_VIDI_ORIGIN: origins.canonical,
    VITE_PASSKEY_ORIGIN: origins.panel,
    VITE_FIREBASE_API_KEY: 'synthetic-public-api-key',
    VITE_FIREBASE_AUTH_DOMAIN: 'vidi-csp-smoke.firebaseapp.com',
    VITE_FIREBASE_PROJECT_ID: 'vidi-csp-smoke',
    VITE_FIREBASE_STORAGE_BUCKET: 'vidi-csp-smoke.appspot.com',
    VITE_FIREBASE_MESSAGING_SENDER_ID: '123456789012',
    VITE_FIREBASE_APP_ID: '1:123456789012:web:0123456789abcdef',
    VITE_FIREBASE_VAPID_KEY: 'B'.repeat(87),
  }
  const result = spawnSync(npx, ['vite', 'build', '--outDir', distDir, '--emptyOutDir'], {
    cwd: dashboardRoot,
    env,
    stdio: 'inherit',
  })
  if (result.status !== 0) throw new Error('synthetic dashboard build failed')

  const indexPath = join(distDir, 'index.html')
  const workerPath = join(distDir, 'firebase-messaging-sw.js')
  if (!existsSync(indexPath) || !existsSync(workerPath)) {
    throw new Error('synthetic build is missing index.html or firebase-messaging-sw.js')
  }
  if (mutation === 'restore-meta') {
    const html = readFileSync(indexPath, 'utf8')
    writeFileSync(indexPath, html.replace('</head>', `  ${OLD_META}\n  </head>`))
  }
  return distDir
}

function copyWithoutWorker(distDir, targetDir) {
  run('cp', ['-R', distDir, targetDir])
  rmSync(join(targetDir, 'firebase-messaging-sw.js'))
  return targetDir
}

function renderTemplate(mutation) {
  let template = readFileSync(resolve(repoRoot, 'services/proxy/vidi.conf'), 'utf8')
  if (mutation === 'drop-worker-allowance') {
    template = template.replace(
      /^(\s*\/firebase-messaging-sw\.js\s*)"[^"]*";$/m,
      '$1"";',
    )
  }
  return template
}

function curlStatus(url, proxyPort) {
  return new Promise((resolvePromise) => {
    const child = spawn(
      'curl',
      [
        '-k', '--silent', '--output', '/dev/null', '--write-out', '%{http_code}', '--max-time', '5',
        '-x', `http://127.0.0.1:${proxyPort}`,
        url,
      ],
      {stdio: ['ignore', 'pipe', 'ignore']},
    )
    let output = ''
    child.stdout.on('data', (chunk) => {
      output += chunk
    })
    child.on('close', () => resolvePromise(output.trim()))
    child.on('error', () => resolvePromise(''))
  })
}

async function waitForStatus(url, proxyPort, expected, timeoutMs = 60_000) {
  const deadline = Date.now() + timeoutMs
  let last = ''
  while (Date.now() < deadline) {
    const status = await curlStatus(url, proxyPort)
    if (status === String(expected)) return
    last = status
    await new Promise((resolvePromise) => setTimeout(resolvePromise, 500))
  }
  throw new Error(`timed out waiting for ${url} (wanted ${expected}, last ${last || 'no response'})`)
}

async function main() {
  const options = parseArgs()
  assertPrerequisites()

  const work = mkdtempSync(join(tmpdir(), 'vidi-csp-'))
  const stateDir = join(work, 'state')
  const tlsDir = join(work, 'tls')
  const distDir = join(work, 'dist')
  const distWithoutWorker = join(work, 'dist-no-worker')
  const dashboardPort = await freePort()
  const missingWorkerPort = await freePort()
  // Browser-facing origins use the default HTTPS port, exactly like
  // production; the CONNECT proxy routes them to the unprivileged container
  // port so no host port 443 (or privileged port) is ever required.
  const canonicalOrigin = `https://${CANONICAL_HOST}`
  const panelOrigin = `https://${PANEL_HOST}`
  const missingWorkerOrigin = 'https://missing.test'
  const uid = `${process.pid}-${randomBytes(3).toString('hex')}`
  const networkName = `vidi-csp-net-${uid}`
  const fixtureName = `vidi-csp-fixture-${uid}`
  const nginxName = `vidi-csp-nginx-${uid}`
  const missingNginxName = `vidi-csp-nginx-missing-${uid}`
  const postgresName = `vidi-csp-postgres-${uid}`
  const containers = [fixtureName, nginxName, missingNginxName, ...(options.operations ? [postgresName] : [])]
  let exitCode = 0
  let proxy = null

  mkdirSync(stateDir, {recursive: true})
  mkdirSync(tlsDir, {recursive: true})
  chmodSync(work, 0o755)
  writeFileSync(join(stateDir, 'control.json'), '{}\n')
  writeFileSync(join(stateDir, 'requests.jsonl'), '')

  try {
    console.log('csp-smoke: resolving pinned Firebase SDK bytes')
    const sdkCache = ensureSdkCache()

    console.log('csp-smoke: generating isolated test certificates')
    generateCertificates(tlsDir)

    console.log(`csp-smoke: building synthetic dashboard${options.mutation ? ` (mutation: ${options.mutation})` : ''}`)
    buildDashboard(distDir, options.mutation, {canonical: canonicalOrigin, panel: panelOrigin})
    copyWithoutWorker(distDir, distWithoutWorker)

    const templatePath = join(work, 'vidi.conf.template')
    writeFileSync(templatePath, renderTemplate(options.mutation))
    const gstaticConfPath = join(work, 'gstatic.conf')
    writeFileSync(
      gstaticConfPath,
      [
        '# Test-only alias: the harness CONNECT proxy routes www.gstatic.com here so',
        '# the pinned worker imports are served from the verified local SDK cache.',
        'server {',
        '    listen 8443 ssl;',
        '    server_name www.gstatic.com;',
        '    ssl_certificate /etc/nginx/tls/fullchain.pem;',
        '    ssl_certificate_key /etc/nginx/tls/privkey.pem;',
        '    location /firebasejs/ {',
        '        proxy_pass http://gstatic:9000;',
        '    }',
        '}',
        '',
      ].join('\n'),
    )
    makeReadable(work)

    run('docker', ['network', 'create', networkName])

    let operationArgs = []
    if (options.operations) {
      console.log('csp-smoke: preparing real Core handlers and production migration chain')
      const binary = join(work, 'core-browser-fixture')
      run(process.env.VIDI_TEST_GO || 'go', ['test', '-c', '-tags=integration', '-o', binary, './internal/api'], {
        cwd: join(repoRoot, 'services/core'), env: {...process.env, CGO_ENABLED: '0'},
      })
      chmodSync(binary, 0o755)
      const databasePort = await freePort()
      run('docker', ['run', '-d', '--name', postgresName, '--network', networkName,
        '--network-alias', 'operations-db', '-p', `127.0.0.1:${databasePort}:5432`,
        '-e', 'POSTGRES_USER=vidi_test', '-e', 'POSTGRES_PASSWORD=vidi_test_password', '-e', 'POSTGRES_DB=vidi_test',
        'timescale/timescaledb:latest-pg16@sha256:75d58b53f3337a6babd3a1cce5e503f2300bdede62dd7d743651deb1a95b6d76'])
      let ready = false
      for (let attempt = 0; attempt < 60; attempt++) {
        const check = spawnSync('docker', ['exec', postgresName, 'pg_isready', '-h', '127.0.0.1', '-U', 'vidi_test', '-d', 'vidi_test'])
        if (check.status === 0) {ready = true; break}
        await new Promise(resolve => setTimeout(resolve, 500))
      }
      if (!ready) throw new Error('isolated operation database did not become ready')
      run(process.env.VIDI_TEST_PYTHON || 'python3', ['-m', 'alembic', 'upgrade', 'head'], {
        cwd: join(repoRoot, 'services/admin'),
        env: {...process.env, SECRET_KEY: 'browser-fixture-secret-not-production', DEV_PASSWORD: 'browser-fixture-password', NANOMDM_WEBHOOK_KEY: 'browser-fixture-webhook', NANOMDM_API_KEY: 'browser-fixture-api', DNS_CREDENTIAL_KEY: 'ab'.repeat(32), DNS_PUBLIC_URL: 'https://dns.test', DATABASE_URL: `postgresql+asyncpg://vidi_test:vidi_test_password@127.0.0.1:${databasePort}/vidi_test`},
      })
      operationArgs = ['-v', `${binary}:/fixture/core-browser:ro`,
        '-e', 'VIDI_BROWSER_DATABASE=postgres://vidi_test:vidi_test_password@operations-db:5432/vidi_test?sslmode=disable']
    }
    console.log('csp-smoke: starting controlled upstream fixture')
    run('docker', [
      'run', '-d', '--name', fixtureName, '--network', networkName,
      '--user', `${process.getuid()}:${process.getgid()}`,
      '--network-alias', 'admin', '--network-alias', 'core', '--network-alias', 'gstatic',
      '--network-alias', 'mdm', '--network-alias', 'dns',
      '-v', `${resolve(dashboardRoot, 'test/csp/fixture-server.mjs')}:/fixture/server.mjs:ro`,
      '-v', `${sdkCache}:/fixture/sdk:ro`,
      '-v', `${stateDir}:/state`,
      '-e', 'VIDI_CSP_STATE=/state',
      ...operationArgs, FIXTURE_IMAGE, 'node', '/fixture/server.mjs',
    ])

    if (options.operations) {
      for (let attempt = 0; attempt < 120 && !existsSync(join(stateDir, 'operations.json')); attempt++) {
        await new Promise(resolve => setTimeout(resolve, 500))
      }
      if (!existsSync(join(stateDir, 'operations.json'))) throw new Error('Core browser fixture did not become ready')
    }
    const nginxMounts = [
      '-v', `${templatePath}:/etc/nginx/templates/default.conf.template:ro`,
      '-v', `${gstaticConfPath}:/etc/nginx/conf.d/zz-gstatic.conf:ro`,
      '-v', `${tlsDir}:/etc/nginx/tls:ro`,
      '-v', `${tlsDir}:/etc/nginx/certs:ro`,
    ]
    const nginxEnv = [
      '-e', `VIDI_DOMAIN=${CANONICAL_HOST}`,
      '-e', `PANEL_DOMAIN=${PANEL_HOST}`,
      '-e', `MDM_DOMAIN=${MDM_HOST}`,
      '-e', `DNS_PUBLIC_HOST=${DNS_HOST}`,
      '-e', 'DNS_PROXY_AUTH_KEY=vidi-csp-test-key',
    ]

    console.log(`csp-smoke: starting rendered production Nginx (${NGINX_IMAGE})`)
    run('docker', [
      'run', '-d', '--name', nginxName, '--network', networkName,
      '-p', `127.0.0.1:${dashboardPort}:8443`, ...nginxMounts, ...nginxEnv,
      '-v', `${distDir}:/usr/share/nginx/html:ro`, NGINX_IMAGE,
    ])
    run('docker', [
      'run', '-d', '--name', missingNginxName, '--network', networkName,
      '-p', `127.0.0.1:${missingWorkerPort}:8443`, ...nginxMounts, ...nginxEnv,
      '-v', `${distWithoutWorker}:/usr/share/nginx/html:ro`, NGINX_IMAGE,
    ])

    proxy = await startConnectProxy((host) => {
      if (host === 'missing.test') return {host: '127.0.0.1', port: missingWorkerPort}
      if (host === CANONICAL_HOST || host === PANEL_HOST || host === MDM_HOST || host === DNS_HOST) {
        return {host: '127.0.0.1', port: dashboardPort}
      }
      if (host === 'www.gstatic.com') return {host: '127.0.0.1', port: dashboardPort}
      // Anything else (including Firebase's googleapis endpoints) must not
      // reach production or the public internet from the test harness.
      return null
    })
    const proxyPort = proxy.address().port

    try {
      await waitForStatus(canonicalOrigin + '/', proxyPort, 200)
      await waitForStatus(missingWorkerOrigin + '/', proxyPort, 200)
    } catch (error) {
      console.error('csp-smoke: harness container logs follow')
      for (const name of [nginxName, missingNginxName, fixtureName]) {
        console.error(`--- docker logs ${name} ---`)
        spawnSync('docker', ['logs', name], {stdio: 'inherit'})
      }
      throw error
    }

    console.log('csp-smoke: validating the rendered Nginx configuration')
    run('docker', ['exec', nginxName, 'nginx', '-t'])
    const rendered = run('docker', ['exec', nginxName, 'nginx', '-T'])
    for (const required of [
      'map $uri $vidi_firebase_worker_script_sources',
      `connect-src 'self' ${canonicalOrigin} wss://${CANONICAL_HOST}`,
      'worker-src \'self\'',
      'try_files $uri =404;',
    ]) {
      if (!rendered.includes(required)) {
        throw new Error(`rendered Nginx config is missing: ${required}`)
      }
    }
    if (rendered.includes('${VIDI_DOMAIN}')) {
      throw new Error('template rendering did not substitute deployment variables')
    }
    if (options.mutation !== 'drop-worker-allowance') {
      if (!rendered.includes(`https://www.gstatic.com/firebasejs/${SDK_VERSION}/firebase-app-compat.js`)) {
        throw new Error('rendered Nginx config lost the pinned worker script allowance')
      }
    } else if (rendered.includes('https://www.gstatic.com/firebasejs/')) {
      throw new Error('drop-worker-allowance mutation did not remove the worker script allowance')
    }

    const state = {
      canonical: canonicalOrigin,
      panel: panelOrigin,
      mdm: `https://${MDM_HOST}`,
      missingWorkerOrigin,
      proxyServer: `http://127.0.0.1:${proxyPort}`,
      stateDir,
      distDir,
      sdkDir: sdkCache,
      workerPath: '/firebase-messaging-sw.js',
      workerImports: Object.keys(SDK_FILES).map(
        (name) => `https://www.gstatic.com/firebasejs/${SDK_VERSION}/${name}`,
      ),
      mutation: options.mutation,
      nginxImage: NGINX_IMAGE,
      operations: options.operations,
    }
    const statePath = join(work, 'state.json')
    writeFileSync(statePath, `${JSON.stringify(state, null, 2)}\n`)

    const playwrightArgs = ['playwright', 'test', '-c', 'test/csp/playwright.config.ts']
    if (options.project) playwrightArgs.push('--project', options.project)
    if (options.grep) playwrightArgs.push('--grep', options.grep)

    console.log(`csp-smoke: running browsers (${options.project || 'chromium, firefox'})`)
    const playwright = spawn(npx, playwrightArgs, {
      cwd: dashboardRoot,
      stdio: 'inherit',
      env: {
        ...process.env,
        VIDI_CSP_STATE: statePath,
        VIDI_CSP_ARTIFACTS: join(work, 'playwright'),
      },
    })
    exitCode = await new Promise((resolvePromise) => playwright.on('exit', (code) => resolvePromise(code ?? 1)))
    if (exitCode !== 0) {
      console.error('csp-smoke: Nginx container log follows')
      spawnSync('docker', ['logs', nginxName], {stdio: 'inherit'})
    }
  } finally {
    if (proxy) proxy.close()
    for (const name of containers) {
      spawnSync('docker', ['rm', '-fv', name], {stdio: 'ignore'})
    }
    spawnSync('docker', ['network', 'rm', networkName], {stdio: 'ignore'})
    if (process.env.VIDI_CSP_KEEP === '1') {
      console.log(`csp-smoke: kept harness state at ${work}`)
    } else {
      rmSync(work, {recursive: true, force: true})
    }
  }
  process.exit(exitCode)
}

main().catch((error) => {
  console.error(`csp-smoke: ${error.message}`)
  process.exit(1)
})