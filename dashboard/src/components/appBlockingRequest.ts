export interface AppBlockingSelectorSnapshot {
  platform: string
  targeting: string
  studentId: string
  applyTo: string
  scope: string
}

export function appBlockingPolicyKey(snapshot: AppBlockingSelectorSnapshot): string {
  return [snapshot.platform, snapshot.targeting, snapshot.studentId, snapshot.applyTo, snapshot.scope].join('|')
}

export function policyResponseOwnsCurrentSelection(
  requestGeneration: number,
  currentGeneration: number,
  requestKey: string,
  currentKey: string,
): boolean {
  return requestGeneration === currentGeneration && requestKey === currentKey
}

export function policySaveTargetsCurrentSelection(
  loadedKey: string,
  currentKey: string,
  ruleKey: string,
): boolean {
  return Boolean(loadedKey) && loadedKey === currentKey && ruleKey === currentKey
}
