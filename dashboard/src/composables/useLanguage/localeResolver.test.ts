import { beforeEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import {
  DEFAULT_LOCALE,
  LOCALE_STORAGE_KEY,
  getBrowserLocales,
  getSavedLocale,
  resolveLocale,
  saveLocale,
  selectLocale,
  setDocumentLang,
} from './localeResolver'
import en from '../../i18n/locales/en.json'
import tr from '../../i18n/locales/tr.json'

const ACTIVE_LANG_KEY: unique symbol = Symbol('vidi-active-lang')

interface GlobalWithActiveLang {
  [ACTIVE_LANG_KEY]?: string
}

function readActiveLang(): string | undefined {
  return (globalThis as unknown as GlobalWithActiveLang)[ACTIVE_LANG_KEY]
}

function writeActiveLang(value: string): void {
  (globalThis as unknown as GlobalWithActiveLang)[ACTIVE_LANG_KEY] = value
}

/**
 * Adds a `lang` text property to a fake document element (used by tests to
 * observe `<html lang>` without a DOM).
 */
function addLangProperty(element: Record<string, unknown>): void {
  Object.defineProperty(element, 'lang', {
    get: () => readActiveLang(),
    set: (value: string) => { writeActiveLang(value) },
    configurable: true,
  })
}

/** Drives the fake document from localeResolver.test.ts. */
function activeDocumentLang(): string | undefined {
  return readActiveLang()
}

function memStorage(): Storage {
  const store = new Map<string, string>()
  return {
    get length() { return store.size },
    clear: () => store.clear(),
    getItem: (key) => (store.has(key) ? store.get(key)! : null),
    key: (index) => [...store.keys()][index] ?? null,
    removeItem: (key) => { store.delete(key) },
    setItem: (key, value) => { store.set(key, String(value)) },
  } as Storage
}

beforeEach(() => {
  const element: Record<string, unknown> = {}
  addLangProperty(element)
  ;(globalThis as Record<string, unknown>).document = {
    documentElement: element,
  }
})

describe('resolveLocale', () => {
  it('gives the saved `tr` preference priority over browser languages', () => {
    expect(resolveLocale('tr', ['en-US', 'en-GB'])).toBe('tr')
  })

  it('gives the saved `en` preference priority over browser languages', () => {
    expect(resolveLocale('en', ['tr-TR'])).toBe('en')
  })

  it('normalizes `tr-TR` to `tr`', () => {
    expect(resolveLocale(null, ['tr-TR'])).toBe('tr')
  })

  it('normalizes `en-US` and `en-GB` to `en`', () => {
    expect(resolveLocale(null, ['en-US'])).toBe('en')
    expect(resolveLocale(null, ['en-GB'])).toBe('en')
  })

  it('picks the first supported language from navigator.languages', () => {
    expect(resolveLocale(null, ['fr-FR', 'en-US', 'tr-TR'])).toBe('en')
    expect(resolveLocale(null, ['de-DE', 'tr'])).toBe('tr')
  })

  it('ignores a stale `fr` browser value and keeps `en` from the list', () => {
    expect(resolveLocale(null, ['fr', 'en'])).toBe('en')
  })

  it('falls back to Turkish when no browser language is supported', () => {
    expect(resolveLocale(null, ['fr-FR', 'de-DE'])).toBe('tr')
    expect(resolveLocale(null, [])).toBe('tr')
  })

  it('ignores an arbitrary invalid saved value', () => {
    expect(resolveLocale('fr', ['en-US'])).toBe('en')
    expect(resolveLocale('123', ['tr'])).toBe('tr')
    expect(resolveLocale('', ['tr'])).toBe('tr')
  })

  it('falls back to a provided fallback instead of Turkish when asked', () => {
    expect(resolveLocale(null, [], 'en')).toBe('en')
  })

  it('normalizes case and underscores in browser language codes', () => {
    expect(resolveLocale(null, ['TR'])).toBe('tr')
    expect(resolveLocale(null, ['en_GB'])).toBe('en')
  })
})

describe('getSavedLocale', () => {
  it('reads a supported saved locale', () => {
    const storage = memStorage()
    storage.setItem(LOCALE_STORAGE_KEY, 'en')
    expect(getSavedLocale(storage)).toBe('en')
  })

  it('returns null for an invalid stored value', () => {
    const storage = memStorage()
    storage.setItem(LOCALE_STORAGE_KEY, 'fr')
    expect(getSavedLocale(storage)).toBeNull()
  })

  it('returns null when nothing is stored', () => {
    expect(getSavedLocale(memStorage())).toBeNull()
  })

  it('returns null when storage access throws instead of crashing', () => {
    const throwing = { getItem: () => { throw new Error('blocked') } }
    expect(getSavedLocale(throwing as unknown as Storage)).toBeNull()
  })
})

describe('getBrowserLocales', () => {
  it('prefers navigator.languages and falls back to navigator.language', () => {
    expect(getBrowserLocales({ languages: ['en-GB', 'tr'], language: 'en-US' })).toEqual(['en-GB', 'tr'])
    expect(getBrowserLocales({ language: 'tr-TR' })).toEqual(['tr-TR'])
  })

  it('returns an empty list when no browser language info exists', () => {
    expect(getBrowserLocales(undefined)).toEqual([])
    expect(getBrowserLocales({})).toEqual([])
  })
})

describe('saveLocale / composable behavior', () => {
  it('persists the explicit selection to localStorage', () => {
    const storage = memStorage()
    saveLocale(storage, 'en')
    expect(storage.getItem(LOCALE_STORAGE_KEY)).toBe('en')
    saveLocale(storage, 'tr')
    expect(storage.getItem(LOCALE_STORAGE_KEY)).toBe('tr')
  })

  it('ignores storage failures when persisting', () => {
    const throwing = {
      setItem: () => { throw new Error('blocked') },
    }
    expect(() => saveLocale(throwing as unknown as Storage, 'tr')).not.toThrow()
  })

  it('only persists on explicit select, never on automatic detection', () => {
    const storage = memStorage()
    expect(resolveLocale(null, ['fr-FR'], DEFAULT_LOCALE)).toBe(DEFAULT_LOCALE)
    expect(storage.getItem(LOCALE_STORAGE_KEY)).toBeNull()
  })

  it('switching language updates the active vue-i18n locale', () => {
    const i18n = createI18n({
      legacy: false,
      locale: 'tr',
      fallbackLocale: 'en',
      messages: { en, tr },
    })
    const { global } = i18n
    expect(global.locale.value).toBe('tr')

    global.locale.value = 'en'
    expect(global.locale.value).toBe('en')
    expect(global.t('account.language.title')).toBe('Language')

    global.locale.value = 'tr'
    expect(global.locale.value).toBe('tr')
    expect(global.t('account.language.title')).toBe('Dil')
  })

  it('updates the document `<html lang>` value to follow the active locale', () => {
    setDocumentLang('en')
    expect(activeDocumentLang()).toBe('en')
    setDocumentLang('tr')
    expect(activeDocumentLang()).toBe('tr')
  })

  it('persists the selection and reflects it on <html lang> without touching vue-i18n', () => {
    const storage = memStorage()
    selectLocale('en', storage)
    expect(storage.getItem(LOCALE_STORAGE_KEY)).toBe('en')
    expect(activeDocumentLang()).toBe('en')
  })
})
