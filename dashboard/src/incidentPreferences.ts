export type IncidentPreference = {
  visible: boolean
  warning_attention?: boolean
  grace_seconds?: number
  attention_seconds?: number
  repeat_threshold?: number
}
export type PreferenceDraft = Required<IncidentPreference>

// Display defaults without turning them into explicit overrides on save.
export function preferencePayload(
  draft: PreferenceDraft,
  saved: IncidentPreference,
  defaults: PreferenceDraft,
): IncidentPreference {
  const result: IncidentPreference = { visible: draft.visible }
  for (const key of [
    'warning_attention',
    'grace_seconds',
    'attention_seconds',
    'repeat_threshold',
  ] as const) {
    if (saved[key] !== undefined || draft[key] !== defaults[key])
      Object.assign(result, { [key]: draft[key] })
  }
  return result
}
