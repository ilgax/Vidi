#!/usr/bin/env node
/**
 * Guard against the CSP meta policy returning to the emitted dashboard.
 *
 * The production Content-Security-Policy is delivered only by the proxy
 * response header. A meta policy in the document would be enforced alongside
 * the header and can only make the effective policy more restrictive.
 */
import {existsSync, readFileSync} from 'node:fs'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const targets = [resolve(root, 'index.html'), resolve(root, 'dist/index.html')]
const metaPolicy = /<meta[^>]*http-equiv\s*=\s*["']?content-security-policy/i

let failed = false
for (const target of targets) {
  if (!existsSync(target)) {
    console.error(`check-built-csp: expected HTML is missing: ${target}`)
    failed = true
    continue
  }
  const html = readFileSync(target, 'utf8')
  if (metaPolicy.test(html)) {
    console.error(`check-built-csp: CSP meta element found in ${target}`)
    failed = true
  }
}

if (failed) {
  process.exit(1)
}
console.log('check-built-csp: no CSP meta element in index.html or dist/index.html')