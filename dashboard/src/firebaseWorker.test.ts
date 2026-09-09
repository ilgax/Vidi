import {readFileSync} from 'node:fs'
import {Script} from 'node:vm'
import {describe, expect, it} from 'vitest'
import {renderFirebaseWorker} from '../firebaseWorker'

const source = readFileSync(new URL('../public/firebase-messaging-sw.js', import.meta.url), 'utf8')
function executeWorker(output: string) {
  const calls: string[] = []
  new Script(output).runInNewContext({
    self: {addEventListener: () => calls.push('click')},
    importScripts: () => calls.push('sdk'),
    firebase: {
      initializeApp: () => calls.push('initialize'),
      messaging: () => calls.push('messaging'),
    },
  })
  return calls
}
describe('Firebase worker deployment configuration', () => {
  it('disables messaging when configuration is incomplete', () => {
    const output = renderFirebaseWorker(source, {VITE_FIREBASE_PROJECT_ID: 'another-project'})
    expect(output).toContain('const firebaseConfig = null')
    expect(() => new Script(output)).not.toThrow()
    expect(executeWorker(output)).toEqual(['click'])
  })
  it('uses the same deployment project and safely escapes configuration strings', () => {
    const output = renderFirebaseWorker(source, {
      VITE_FIREBASE_API_KEY: 'public-key', VITE_FIREBASE_PROJECT_ID: 'school-project',
      VITE_FIREBASE_MESSAGING_SENDER_ID: '123', VITE_FIREBASE_APP_ID: 'app"\\id',
      VITE_FIREBASE_VAPID_KEY: 'public-vapid',
    })
    expect(output).toContain('"projectId":"school-project"')
    expect(output).not.toContain('vidifirebase')
    expect(() => new Script(output)).not.toThrow()
    expect(executeWorker(output)).toEqual(['click', 'sdk', 'sdk', 'initialize', 'messaging'])
  })
})
