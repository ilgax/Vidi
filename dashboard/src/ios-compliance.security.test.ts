import { readFileSync } from 'node:fs'
import { expect, it, vi } from 'vitest'
import ts from 'typescript'
import { ref } from 'vue'
import { parse } from '@vue/compiler-sfc'

it('loads only safe state and requires developer confirmation before requesting a seed', async () => {
  const source = readFileSync(new URL('./components/IOSCompliancePanel.vue', import.meta.url), 'utf8')
  const script = ts.createSourceFile('panel.ts', parse(source).descriptor.scriptSetup!.content, ts.ScriptTarget.Latest, true, ts.ScriptKind.TS)
  const functions = script.statements
    .filter(node => ts.isFunctionDeclaration(node) && ['load', 'secretAction', 'incidentChanged'].includes(node.name?.text ?? ''))
    .map(node => node.getText(script)).join('\n')
  const state = {
    state: ref(null), error: ref(false), working: ref(false), secret: ref(null),
    developer: ref(true), props: { deviceId: 'device-one' },
  }
  const api = {
    get: vi.fn().mockResolvedValue({ data: { data: { freshness: 'never_checked' } } }),
    post: vi.fn().mockResolvedValue({ data: { data: { seed: 'sensitive', future_slots: [] } } }),
  }
  const window = { confirm: vi.fn().mockReturnValue(false) }
  const handlers = new Function('refs', 'api', 'window', `
    const {${Object.keys(state).join(',')}} = refs;
    let disposed = false, hide; const t = x => x;
    ${ts.transpile(functions, { target: ts.ScriptTarget.ES2022 })}
    return {load, secretAction, incidentChanged};
  `)(state, api, window)
  vi.useFakeTimers()
  try {
    await handlers.load()
    expect(api.get).toHaveBeenCalledWith('/teacher/devices/device-one/ios/compliance')
    expect(api.post).not.toHaveBeenCalled()
    await handlers.secretAction('reveal')
    expect(api.post).not.toHaveBeenCalled()
    window.confirm.mockReturnValue(true)
    state.developer.value = false
    await handlers.secretAction('reveal')
    expect(api.post).not.toHaveBeenCalled()
    state.developer.value = true
    await handlers.secretAction('reveal')
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/teacher/devices/device-one/ios/compliance/secret', { action: 'reveal', confirmed: true })
    expect(state.secret.value).toMatchObject({ seed: 'sensitive' })
    vi.advanceTimersByTime(60000)
    expect(state.secret.value).toBeNull()
    api.get.mockClear()
    api.get.mockResolvedValueOnce({ data: { data: { incident: { device_id: 'other-device' } } } })
    await handlers.incidentChanged({ id: 'incident-one' })
    expect(api.get).toHaveBeenCalledTimes(1)
    api.get.mockResolvedValueOnce({ data: { data: { incident: { device_id: 'device-one' } } } })
    await handlers.incidentChanged({ id: 'incident-two' })
    expect(api.get).toHaveBeenLastCalledWith('/teacher/devices/device-one/ios/compliance')
  } finally { vi.useRealTimers() }
})
