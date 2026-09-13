export interface NavigationItem {
  path: string
  label: string
  icon: string
  group: 'workspace' | 'operations'
  devOnly?: boolean
  audience?: 'teacher' | 'dev'
}

const items: NavigationItem[] = [
  { path: '/', label: 'console.overview', icon: 'grid', group: 'workspace' },
  { path: '/alerts', label: 'nav.alerts', icon: 'bell', group: 'workspace', audience: 'teacher' },
  { path: '/students', label: 'nav.students', icon: 'people', group: 'workspace' },
  { path: '/tokens', label: 'nav.tokens', icon: 'enroll', group: 'workspace' },
  { path: '/blocks', label: 'nav.blocks', icon: 'shield', group: 'workspace' },
  { path: '/system-alerts', label: 'incidents.system', icon: 'pulse', group: 'operations', devOnly: true, audience: 'dev' },
  { path: '/operations', label: 'console.operations', icon: 'tool', group: 'operations', devOnly: true },
  { path: '/metrics', label: 'nav.metrics', icon: 'chart', group: 'operations', devOnly: true },
  { path: '/teachers', label: 'nav.teachers', icon: 'people', group: 'operations', devOnly: true },
  { path: '/impersonate', label: 'nav.impersonate', icon: 'switch', group: 'operations', devOnly: true },
  { path: '/backups', label: 'console.backups', icon: 'archive', group: 'operations', devOnly: true },
  { path: '/android-updates', label: 'nav.android_updates', icon: 'download', group: 'operations', devOnly: true },
  { path: '/maintenance', label: 'home.maintenance.title', icon: 'tool', group: 'operations', devOnly: true },
]

export function navigationForRole(role: string): NavigationItem[] {
  return items.filter(item => !item.devOnly || role === 'dev')
}

export function matchesNavigation(path: string, target: string): boolean {
  return path === target || (target !== '/' && path.startsWith(`${target}/`))
}
