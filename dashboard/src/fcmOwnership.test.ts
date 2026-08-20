import {describe, expect, it} from 'vitest'
import {shouldDisplayForegroundNotification} from './fcmOwnership'

describe('foreground FCM ownership', () => {
  it('does not display notifications without an authenticated session', () => {
    expect(shouldDisplayForegroundNotification(null, 'teacher-a')).toBe(false)
  })

  it('rejects a notification addressed to another account', () => {
    expect(shouldDisplayForegroundNotification('teacher-b', 'teacher-a')).toBe(false)
    expect(shouldDisplayForegroundNotification('teacher-a', 'teacher-a')).toBe(true)
  })

  it('keeps compatibility with notifications that have no recipient metadata', () => {
    expect(shouldDisplayForegroundNotification('teacher-a')).toBe(true)
  })
})
