import {describe, expect, it} from 'vitest'
import {
  appBlockingPolicyKey,
  policyResponseOwnsCurrentSelection,
  policySaveTargetsCurrentSelection,
} from './appBlockingRequest'

describe('app-blocking request ownership', () => {
  const studentA = appBlockingPolicyKey({
    platform: 'android',
    targeting: 'student',
    studentId: 'student-a',
    applyTo: 'all',
    scope: 'student',
  })
  const studentB = appBlockingPolicyKey({
    platform: 'android',
    targeting: 'student',
    studentId: 'student-b',
    applyTo: 'all',
    scope: 'student',
  })

  it('lets B replace A and rejects A when its slow response arrives late', () => {
    expect(policyResponseOwnsCurrentSelection(2, 2, studentB, studentB)).toBe(true)
    expect(policyResponseOwnsCurrentSelection(1, 2, studentA, studentB)).toBe(false)
  })

  it('includes platform and device scope in the ownership key', () => {
    const iosDevice = appBlockingPolicyKey({
      platform: 'ios',
      targeting: 'student',
      studentId: 'student-b',
      applyTo: 'device-2',
      scope: 'device',
    })
    expect(iosDevice).not.toBe(studentB)
    expect(policyResponseOwnsCurrentSelection(3, 3, iosDevice, studentB)).toBe(false)
  })

  it('only allows saving a rule from the loaded current policy', () => {
    expect(policySaveTargetsCurrentSelection(studentB, studentB, studentB)).toBe(true)
    expect(policySaveTargetsCurrentSelection(studentA, studentB, studentA)).toBe(false)
    expect(policySaveTargetsCurrentSelection('', studentB, studentB)).toBe(false)
  })
})
