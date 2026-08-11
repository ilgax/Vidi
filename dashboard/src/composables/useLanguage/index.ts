import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  DEFAULT_LOCALE,
  SUPPORTED_LOCALES,
  selectLocale,
} from './localeResolver'
import type { SupportedLocale } from './localeResolver'

export const LANGUAGE_OPTIONS: ReadonlyArray<{ value: SupportedLocale; label: string }> = [
  { value: 'tr', label: 'Türkçe' },
  { value: 'en', label: 'English' },
]

export function useLanguage() {
  const { locale } = useI18n()

  const selected = ref<SupportedLocale>(locale.value as SupportedLocale)

  function applyLocale(next: SupportedLocale) {
    selected.value = next
    locale.value = next
  }

  return {
    supportedLocales: SUPPORTED_LOCALES,
    options: LANGUAGE_OPTIONS,
    locale: selected,
    applyLocale,
  }
}

/**
 * Persists the user's explicit choice, reflects it on `<html lang>`, and
 * updates the reactive vue-i18n locale immediately (no reload).
 */
export function select(localeValue: SupportedLocale): void {
  selectLocale(localeValue)
  const { locale } = useI18n()
  locale.value = localeValue
}

export { DEFAULT_LOCALE, selectLocale, SUPPORTED_LOCALES }

export type { SupportedLocale }
