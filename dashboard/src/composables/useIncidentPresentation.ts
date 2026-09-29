import { useI18n } from 'vue-i18n'
import type { ComputedRef } from 'vue'
export function useIncidentPresentation(system: ComputedRef<boolean>) {
const { t, te } = useI18n()
function title(type: string, historical = false, app?: string) {
  if (app && type === 'ios_restricted_app_installed') return t('compliance.incident_title', { app })
  if (historical && type === 'android_user_switch')
    return t('incidents.switch_history_title')
  const key = `incidents.types.${type}.${system.value ? 'dev_title' : 'title'}`
  return te(key) ? t(key) : t(`incidents.types.${type}.title`)
}
function description(type: string, historical = false, app?: string) {
  if (app && type === 'ios_restricted_app_installed') return t('compliance.incident_description', { app })
  if (historical && type === 'android_user_switch')
    return t('incidents.switch_history_description')
  return t(
    `incidents.types.${type}.${system.value ? 'dev_description' : 'description'}`,
  )
}
function action(type: string) {
  return t(`incidents.types.${type}.action`)
}
function formatDate(iso: string) {
  return new Date(iso).toLocaleString(undefined, {dateStyle: 'medium', timeStyle: 'short'})
}
function age(iso: string) {
  const minutes = Math.max(
    0,
    Math.floor((Date.now() - new Date(iso).getTime()) / 60000),
  )
  return minutes < 60
    ? t('incidents.minutes', { count: minutes })
    : t('incidents.hours', { count: Math.floor(minutes / 60) })
}
return { title, description, action, formatDate, age }
}
