import {createI18n} from 'vue-i18n'
import en from './locales/en.json'
import tr from './locales/tr.json'
import {
  getBrowserLocales,
  getSavedLocale,
  resolveLocale,
} from '../composables/useLanguage/localeResolver'

const initialLocale = resolveLocale(
  getSavedLocale(typeof localStorage !== 'undefined' ? localStorage : undefined),
  getBrowserLocales(typeof navigator !== 'undefined' ? navigator : undefined),
)

export const i18n = createI18n({
  legacy: false, // use Composition API
  locale: initialLocale, // explicit preference, else browser language, else tr
  fallbackLocale: 'en',
  messages: {
    en,
    tr
  }
})
