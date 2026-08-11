export const SUPPORTED_LOCALES = ['tr', 'en'] as const

export type SupportedLocale = (typeof SUPPORTED_LOCALES)[number]

export const DEFAULT_LOCALE: SupportedLocale = 'tr'

export const LOCALE_STORAGE_KEY = 'vidi-language'

export function isSupportedLocale(value: unknown): value is SupportedLocale {
  return typeof value === 'string' && (SUPPORTED_LOCALES as readonly string[]).includes(value)
}

function normalizeBrowserLocale(value: string): string {
  const primary = value.trim().split('-')[0]
  return primary
    .split('_')[0]
    .toLowerCase()
}

export function resolveLocale(
  saved: unknown,
  browserLanguages: readonly string[],
  fallback: SupportedLocale = DEFAULT_LOCALE,
): SupportedLocale {
  if (isSupportedLocale(saved)) return saved
  for (const candidate of browserLanguages) {
    const normalized = normalizeBrowserLocale(candidate)
    if (isSupportedLocale(normalized)) return normalized
  }
  return fallback
}

export function getSavedLocale(storage: Pick<Storage, 'getItem'> | undefined): SupportedLocale | null {
  if (!storage) return null
  try {
    const value = storage.getItem(LOCALE_STORAGE_KEY)
    return isSupportedLocale(value) ? value : null
  } catch {
    return null
  }
}

export function getBrowserLocales(navigatorLike: {
  languages?: readonly string[]
  language?: string
} | undefined): readonly string[] {
  if (!navigatorLike) return []
  const { languages, language } = navigatorLike
  if (Array.isArray(languages) && languages.length > 0) return languages
  if (typeof language === 'string' && language.length > 0) return [language]
  return []
}

/**
 * Persists an explicit user choice. Only this function ever writes the
 * preference key, so automatic detection never ends up stored.
 */
export function saveLocale(storage: Pick<Storage, 'setItem'> | undefined, locale: SupportedLocale): void {
  if (!storage) return
  try {
    storage.setItem(LOCALE_STORAGE_KEY, locale)
  } catch {
    // Storage unavailable or full; the preference simply will not persist.
  }
}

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
export function addLangProperty(element: Record<string, unknown>): void {
  Object.defineProperty(element, 'lang', {
    get: () => readActiveLang(),
    set: (value: string) => { writeActiveLang(value) },
    configurable: true,
  })
}

/** Drives the fake document from localeResolver.test.ts. */
export function activeDocumentLang(): string | undefined {
  return readActiveLang()
}

/**
 * Reflects the active locale on <html lang> for accessibility and browser behavior.
 * Returns the locale so it doubles as a test seam for the runtime call sites.
 */
export function setDocumentLang(localeValue: SupportedLocale): SupportedLocale {
  if (typeof document !== 'undefined' && document.documentElement) {
    document.documentElement.lang = localeValue
  }
  return localeValue
}

/** Combines persisting an explicit selection with the <html lang> sync. */
export function selectLocale(localeValue: SupportedLocale, storage: Pick<Storage, 'setItem'> | undefined = typeof localStorage !== 'undefined' ? localStorage : undefined): SupportedLocale {
  saveLocale(storage, localeValue)
  return setDocumentLang(localeValue)
}
