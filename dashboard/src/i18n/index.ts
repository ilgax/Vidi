import {createI18n} from 'vue-i18n'
import en from './locales/en.json'
import tr from './locales/tr.json'

export const i18n = createI18n({
  legacy: false, // use Composition API
  locale: 'tr', // primary users are Turkish-speaking teachers and students
  fallbackLocale: 'en',
  messages: {
    en,
    tr
  }
})
