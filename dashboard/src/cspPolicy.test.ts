import {readFileSync} from 'node:fs'
import {describe, expect, it} from 'vitest'

const indexHtml = readFileSync(new URL('../index.html', import.meta.url), 'utf8')
const proxyConfig = readFileSync(new URL('../../services/proxy/vidi.conf', import.meta.url), 'utf8')
const workerSource = readFileSync(new URL('../public/firebase-messaging-sw.js', import.meta.url), 'utf8')

const cspMetaPattern = /<meta[^>]*http-equiv\s*=\s*["']?content-security-policy/i

function workerImportScripts(source: string): string[] {
  return [...source.matchAll(/importScripts\('([^']+)'\)/g)].map((match) => match[1])
}

function mapBlock(config: string, variable: string): string {
  const start = config.indexOf(`map $uri $${variable}`)
  expect(start).toBeGreaterThanOrEqual(0)
  const open = config.indexOf('{', start)
  const close = config.indexOf('}', open)
  expect(open).toBeGreaterThanOrEqual(0)
  expect(close).toBeGreaterThan(open)
  return config.slice(open + 1, close)
}

function proxyPolicyLines(config: string): string[] {
  return config
    .split('\n')
    .filter((line) => line.includes('add_header Content-Security-Policy'))
}

describe('dashboard CSP delivery', () => {
  it('ships no enforcing or report-only CSP meta element in the source HTML', () => {
    expect(cspMetaPattern.test(indexHtml)).toBe(false)
    expect(indexHtml).toContain('<div id="app"></div>')
    expect(indexHtml).toContain('type="module"')
  })

  it('keeps the single production policy in the dashboard server only', () => {
    const policies = proxyPolicyLines(proxyConfig)
    expect(policies).toHaveLength(2)
    const dashboard = policies.find((line) => line.includes('$vidi_firebase_worker_script_sources'))
    const mdm = policies.find((line) => !line.includes('$vidi_firebase_worker_script_sources'))
    expect(dashboard).toBeDefined()
    expect(mdm).toBeDefined()

    expect(dashboard).toContain("default-src 'self'")
    expect(dashboard).toContain(
      "script-src 'self' https://*.firebaseio.com https://apis.google.com $vidi_firebase_worker_script_sources;",
    )
    expect(dashboard).toContain(
      "connect-src 'self' https://${VIDI_DOMAIN} wss://${VIDI_DOMAIN} https://*.googleapis.com;",
    )
    expect(dashboard).toContain("worker-src 'self'")
    expect(dashboard).toContain("frame-ancestors 'none'")
    for (const forbidden of [
      "'unsafe-inline'",
      "'unsafe-eval'",
      'script-src *',
      'connect-src *',
      "connect-src 'self' wss:;",
      "connect-src https:;",
    ]) {
      expect(dashboard).not.toContain(forbidden)
    }
    expect(mdm).not.toContain('gstatic')
    expect(mdm).not.toContain('$vidi_firebase_worker_script_sources')
    expect(mdm).not.toContain('worker-src')
  })

  it('maps the pinned worker imports to the exact worker $uri only', () => {
    const block = mapBlock(proxyConfig, 'vidi_firebase_worker_script_sources')
    const imports = workerImportScripts(workerSource)
    expect(imports).toHaveLength(2)

    expect(block).toContain('default "";')
    const exact = block
      .split('\n')
      .map((line) => line.trim())
      .filter((line) => line.startsWith('/firebase-messaging-sw.js '))
    expect(exact).toHaveLength(1)
    expect(exact[0].slice(exact[0].indexOf('"') + 1, exact[0].lastIndexOf('"'))).toBe(
      imports.join(' '),
    )
    expect(block).not.toContain('~')
    expect(block).not.toContain('*')
    // The pinned URLs exist only in the worker map, nowhere else in the policy.
    expect(proxyConfig.match(/firebasejs\/12\.11\.0/g)).toHaveLength(2)
  })

  it('serves the worker from an exact static location without a document fallback', () => {
    const start = proxyConfig.indexOf('location = /firebase-messaging-sw.js')
    expect(start).toBeGreaterThanOrEqual(0)
    const open = proxyConfig.indexOf('{', start)
    const close = proxyConfig.indexOf('}', open)
    const block = proxyConfig.slice(open + 1, close)
    expect(block).toContain('try_files $uri =404;')
    expect(block).not.toContain('add_header')
    expect(block).not.toContain('proxy_pass')
  })

  it('keeps the worker imports pinned to a single Firebase compat version', () => {
    const versions = new Set(
      workerImportScripts(workerSource).flatMap((url) => {
        const match = /firebasejs\/([^/]+)\//.exec(url)
        return match ? [match[1]] : []
      }),
    )
    expect([...versions]).toEqual(['12.11.0'])
  })
})