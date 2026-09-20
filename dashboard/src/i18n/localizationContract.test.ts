import {existsSync, readdirSync, readFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {describe, expect, it} from 'vitest'
import {i18n} from './index'
import en from './locales/en.json'
import tr from './locales/tr.json'

function flatten(value: unknown, prefix = '', result: Record<string, string> = {}): Record<string, string> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return result
  for (const [key, child] of Object.entries(value)) {
    const path = prefix ? `${prefix}.${key}` : key
    if (child && typeof child === 'object' && !Array.isArray(child)) flatten(child, path, result)
    else result[path] = String(child)
  }
  return result
}

function vueFiles(directory: string): string[] {
  return readdirSync(directory, {withFileTypes: true}).flatMap((entry) => {
    const path = `${directory}/${entry.name}`
    if (entry.isDirectory()) return vueFiles(path)
    return entry.isFile() && entry.name.endsWith('.vue') ? [path] : []
  })
}

function runtimeSourceFiles(directory: string): string[] {
  return readdirSync(directory, {withFileTypes: true}).flatMap((entry) => {
    const path = `${directory}/${entry.name}`
    if (entry.isDirectory()) return runtimeSourceFiles(path)
    if (!entry.isFile() || entry.name.endsWith('.test.ts')) return []
    return entry.name.endsWith('.vue') || entry.name.endsWith('.ts') ? [path] : []
  })
}

const sourceRoot = fileURLToPath(new URL('..', import.meta.url)).replaceAll('\\', '/')
const dashboardRoot = fileURLToPath(new URL('../..', import.meta.url)).replaceAll('\\', '/')
const projectRoot = fileURLToPath(new URL('../../..', import.meta.url)).replaceAll('\\', '/')
const translatedAttributes = /(?:^|\s)(?:title|placeholder|aria-label)="[^"{]*[A-Za-zÇĞİÖŞÜçğıöşü][^"]*"/
const boundLiteralAttribute = /:(?:title|placeholder|aria-label)="[^"]*['"][A-Za-zÇĞİÖŞÜçğıöşü]/
const textNode = />([^<>{}]*[A-Za-zÇĞİÖŞÜçğıöşü][^<>{}]*)<\//g

describe('V182 dashboard localization contract', () => {
  it('starts with a supported locale and keeps Turkish as the fallback', () => {
    expect(['tr', 'en']).toContain(i18n.global.locale.value)
    expect(i18n.global.fallbackLocale.value).toBe('en')
    expect(readFileSync(`${dashboardRoot}/index.html`, 'utf8')).toContain('<html lang="tr">')
  })

  it('keeps the English and Turkish locale trees in exact key parity', () => {
    const english = flatten(en)
    const turkish = flatten(tr)
    expect(Object.keys(turkish).sort()).toEqual(Object.keys(english).sort())

    const allowedIdenticalValues = new Set([
      'blocks.categories.names.facebook',
      'blocks.categories.names.tiktok',
      'blocks.categories.names.twitter',
      'blocks.filter.domain_placeholder',
      'app.notification_title',
      'app.ip_types.vpn',
      'app.ip_types.tor',
      'student_detail.devices.platform',
      'student_detail.devices.asn',
      'device_detail.info.platform',
      'device_detail.info.model',
      'device_detail.info.udid',
      'device_detail.info.asn',
      'login.title',
      'web_activity.browser.chrome',
      'web_activity.browser.firefox',
      'web_activity.browser.edge',
      'web_activity.browser.brave',
      'web_activity.browser.samsung_internet',
      'web_activity.visited',
      'media_activity.entry_range',
      'student_detail.activity.filter_web',
    ])
    const unexpectedIdenticalValues = Object.keys(english).filter((key) => (
      english[key] === turkish[key] && !allowedIdenticalValues.has(key)
    ))
    expect(unexpectedIdenticalValues).toEqual([])
  })

  it('routes user-facing Vue text through i18n', () => {
    const violations: string[] = []

    for (const file of vueFiles(sourceRoot)) {
      const source = readFileSync(file, 'utf8')
      source.split(/\r?\n/).forEach((line, index) => {
        if (translatedAttributes.test(line)) violations.push(`${file}:${index + 1}: static attribute`)
        if (boundLiteralAttribute.test(line) && !line.includes('$t(')) violations.push(`${file}:${index + 1}: bound literal`)
        for (const match of line.matchAll(textNode)) {
          if (match[1]?.trim() !== 'Vidi') violations.push(`${file}:${index + 1}: text node`)
        }
      })
    }

    expect(violations).toEqual([])
  })

  it('defines every statically referenced translation key in both locales', () => {
    const english = flatten(en)
    const turkish = flatten(tr)
    const missing: string[] = []
    const staticKey = /(?:\$t|(?<![\w$])t)\(\s*(['"])([^'"]+)\1\s*[,)]/g

    for (const file of runtimeSourceFiles(sourceRoot)) {
      const source = readFileSync(file, 'utf8')
      for (const match of source.matchAll(staticKey)) {
        const key = match[2]
        if (!(key in english) || !(key in turkish)) missing.push(`${file}: ${key}`)
      }
    }

    expect(missing).toEqual([])
  })

  it('uses consistent natural Turkish product terminology', () => {
    const turkish = flatten(tr)
    const joined = Object.values(turkish).join('\n')

    expect(joined).not.toMatch(/\bImpersonate\b|\(Passkey\)|\(Hit\)|\(Miss\)|\(Upstream\)/)
    expect(turkish['nav.teachers']).toBe('Öğretmenler')
    expect(turkish['nav.tokens']).toBe('Kayıt Kodları')
  })
})

describe('V183 product branding contract', () => {
  it('uses Vidi on every live product-name surface', () => {
    const dashboardFiles = [
      `${dashboardRoot}/index.html`,
      `${dashboardRoot}/public/manifest.json`,
      `${dashboardRoot}/src/i18n/locales/en.json`,
      `${dashboardRoot}/src/i18n/locales/tr.json`,
    ]
    const repositoryFiles = [
      'services/admin/app/config.py',
      'services/core/internal/api/mdm_profile.go',
    ].map((file) => `${projectRoot}/${file}`).filter(existsSync)
    const brandedFiles = [...dashboardFiles, ...repositoryFiles]
    const legacyBrand = /Sayaç Kaç Net|sayackacnet/i
    const violations = brandedFiles.filter((file) => legacyBrand.test(readFileSync(file, 'utf8')))

    expect(violations).toEqual([])
    for (const file of brandedFiles) {
      expect(readFileSync(file, 'utf8')).toContain('Vidi')
    }
  })
})

describe('integrity localization contract', () => {
  it('provides localized Unknown labels when app recognition has no verdict', () => {
    expect(en.device_detail.integrity.app_recognition.UNKNOWN).toBe('Unknown')
    expect(tr.device_detail.integrity.app_recognition.UNKNOWN).toBe('Bilinmiyor')
  })
})
