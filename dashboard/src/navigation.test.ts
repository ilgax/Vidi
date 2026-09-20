import { describe, expect, it } from 'vitest'
import { matchesNavigation, navigationForRole } from './navigation'

describe('workspace navigation', () => {
  it('keeps operational destinations out of teacher and unknown-role navigation', () => {
    for (const role of ['teacher', 'student', '']) {
      expect(navigationForRole(role).every(item => !item.devOnly && item.group === 'workspace')).toBe(true)
    }
    expect(navigationForRole('dev').filter(item => item.group === 'operations')).toHaveLength(7)
    expect(navigationForRole('dev').some(item => item.path === '/operations')).toBe(true)
    expect(navigationForRole('dev').some(item => item.path === '/impersonate')).toBe(false)
  })

  it('keeps audience badges separate', () => {
    expect(navigationForRole('teacher').filter(item => item.audience).map(item => item.audience)).toEqual(['teacher'])
    expect(navigationForRole('dev').filter(item => item.audience).map(item => item.audience)).toEqual(['teacher', 'dev'])
  })

  it('matches nested pages without activating the overview or a partial path', () => {
    expect(matchesNavigation('/students/123', '/students')).toBe(true)
    expect(matchesNavigation('/students/123', '/')).toBe(false)
    expect(matchesNavigation('/students-other', '/students')).toBe(false)
    expect(matchesNavigation('/', '/')).toBe(true)
  })
})
