import {readFileSync, writeFileSync} from 'node:fs'
import type {Page} from '@playwright/test'

export interface FixtureRequest {
  time: number
  service?: 'api' | 'gstatic'
  method?: string
  path?: string
  origin?: string
  authorization?: string
  contentType?: string
  status?: number
  bytes?: number
  idempotency?: boolean
}

export interface HarnessState {
  canonical: string
  panel: string
  mdm: string
  missingWorkerOrigin: string
  proxyServer: string
  stateDir: string
  distDir: string
  sdkDir: string
  workerPath: string
  workerImports: string[]
  mutation: string
  nginxImage: string
  operations?: boolean
}

const statePath = process.env.VIDI_CSP_STATE
if (!statePath) {
  throw new Error('VIDI_CSP_STATE is required; run this suite through npm run test:csp')
}
export const state: HarnessState = JSON.parse(readFileSync(statePath, 'utf8'))

export function setControl(control: Record<string, string>): void {
  writeFileSync(`${state.stateDir}/control.json`, `${JSON.stringify(control)}\n`)
}

export function requests(): FixtureRequest[] {
  // The fixture and Core append concurrently. Ignore an unfinished trailing
  // write when a Playwright assertion reads the file between those writes.
  const contents = readFileSync(`${state.stateDir}/requests.jsonl`, 'utf8')
  return contents.slice(0, contents.lastIndexOf('\n') + 1)
    .split('\n')
    .filter(Boolean)
    .map((line) => JSON.parse(line) as FixtureRequest)
}

export function clearRequests(): void {
  writeFileSync(`${state.stateDir}/requests.jsonl`, '')
}

export function loginPosts(origin: string): FixtureRequest[] {
  return requests().filter(
    (request) => request.method === 'POST' && request.path === '/api/auth/login' && request.origin === origin,
  )
}

export function gstaticRequests(path: string): FixtureRequest[] {
  return requests().filter((request) => request.service === 'gstatic' && request.path === path)
}

export async function trackCspViolations(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const target = window as unknown as {__vidiCspViolations: Array<Record<string, string>>}
    target.__vidiCspViolations = []
    document.addEventListener('securitypolicyviolation', (event) => {
      target.__vidiCspViolations.push({
        blockedURI: event.blockedURI,
        violatedDirective: event.violatedDirective,
        sourceFile: event.sourceFile ?? '',
      })
    })
  })
}

export async function cspViolations(page: Page): Promise<Array<Record<string, string>>> {
  return page.evaluate(
    () => (window as unknown as {__vidiCspViolations?: Array<Record<string, string>>}).__vidiCspViolations ?? [],
  )
}

export async function submitPasswordLogin(
  page: Page,
  host: string,
  credentials: {name?: string; password?: string} = {},
): Promise<void> {
  await page.goto(`${host}/login`)
  await page.fill('#login-name', credentials.name ?? 'teacher@test')
  await page.fill('#login-password', credentials.password ?? 'correct-password')
  await page.click('button[type="submit"]')
}

export async function waitForDashboard(page: Page, host: string): Promise<void> {
  const expectedHost = new URL(host).host
  await page.waitForURL((url) => url.host === expectedHost && url.pathname === '/', {timeout: 30_000})
}

export async function storedToken(page: Page): Promise<string | null> {
  return page.evaluate(() => localStorage.getItem('token'))
}

export function localFileRelative(htmlPath: string, matcher: RegExp): string {
  const html = readFileSync(htmlPath, 'utf8')
  const match = matcher.exec(html)
  if (!match) throw new Error(`no asset matched ${matcher} in ${htmlPath}`)
  return match[1]
}
