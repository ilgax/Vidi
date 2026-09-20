import {readFileSync} from 'node:fs'
import {Script} from 'node:vm'
import {describe, expect, it} from 'vitest'
import {renderFirebaseWorker} from '../firebaseWorker'

const source = readFileSync(new URL('../public/firebase-messaging-sw.js', import.meta.url), 'utf8')

function loadWorker(output: string) {
  const calls: string[] = []
  const listeners: Record<string, (event: any) => void> = {}
  const opened: string[] = []
  const waited: unknown[] = []
  const state = {closed: 0, stopped: 0}
  const click = (url?: string) => {
    const event = {
      notification:
        url === undefined
          ? {}
          : {
              data: {FCM_MSG: {data: {url}}},
              close: () => {
                state.closed += 1
              },
            },
      stopImmediatePropagation: () => {
        state.stopped += 1
      },
      waitUntil: (value: unknown) => waited.push(value),
    }
    listeners.notificationclick(event)
  }
  new Script(output).runInNewContext({
    URL,
    self: {
      addEventListener: (name: string, handler: (event: any) => void) => {
        calls.push(name)
        listeners[name] = handler
      },
      location: {origin: 'https://vidi.example.com'},
      clients: {
        openWindow: (url: string) => {
          opened.push(url)
          return Promise.resolve(null)
        },
      },
    },
    importScripts: () => calls.push('sdk'),
    firebase: {
      initializeApp: () => calls.push('initialize'),
      messaging: () => calls.push('messaging'),
    },
  })
  return {calls, listeners, opened, waited, state, click}
}

function executeWorker(output: string) {
  return loadWorker(output).calls
}

describe('Firebase worker deployment configuration', () => {
  it('disables messaging when configuration is incomplete', () => {
    const output = renderFirebaseWorker(source, {VITE_FIREBASE_PROJECT_ID: 'another-project'})
    expect(output).toContain('const firebaseConfig = null')
    expect(output).not.toContain('VIDI_FIREBASE_CONFIG')
    expect(() => new Script(output)).not.toThrow()
    expect(executeWorker(output)).toEqual(['notificationclick'])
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
    expect(executeWorker(output)).toEqual(['notificationclick', 'sdk', 'sdk', 'initialize', 'messaging'])
  })

  it('injects only the expected public configuration and never server secrets', () => {
    const output = renderFirebaseWorker(source, {
      VITE_FIREBASE_API_KEY: 'public-key',
      VITE_FIREBASE_AUTH_DOMAIN: 'school.firebaseapp.com',
      VITE_FIREBASE_PROJECT_ID: 'school-project',
      VITE_FIREBASE_STORAGE_BUCKET: 'school.appspot.com',
      VITE_FIREBASE_MESSAGING_SENDER_ID: '123',
      VITE_FIREBASE_APP_ID: '1:123:web:abc',
      VITE_FIREBASE_VAPID_KEY: 'public-vapid',
      FIREBASE_SERVICE_ACCOUNT_SECRET: 'super-secret',
      GOOGLE_APPLICATION_CREDENTIALS: '/secrets/service-account.json',
    })

    for (const key of ['apiKey', 'authDomain', 'projectId', 'storageBucket', 'messagingSenderId', 'appId']) {
      expect(output).toContain(`"${key}":`)
    }
    expect(output).not.toContain('VIDI_FIREBASE_CONFIG')
    expect(output).not.toContain('super-secret')
    expect(output).not.toContain('service-account.json')
  })

  it('keeps the click handler installed before Firebase and never displays a second notification', () => {
    const output = renderFirebaseWorker(source, {
      VITE_FIREBASE_API_KEY: 'public-key', VITE_FIREBASE_PROJECT_ID: 'school-project',
      VITE_FIREBASE_MESSAGING_SENDER_ID: '123', VITE_FIREBASE_APP_ID: '1:123:web:abc',
      VITE_FIREBASE_VAPID_KEY: 'public-vapid',
    })
    const worker = loadWorker(output)

    // A single click listener registered before the SDK loads; background
    // messages with a notification payload are displayed once by the browser.
    expect(Object.keys(worker.listeners)).toEqual(['notificationclick'])
    expect(worker.calls.indexOf('notificationclick')).toBeLessThan(worker.calls.indexOf('sdk'))
    expect(output).not.toContain('showNotification')
    expect(output).not.toContain('onBackgroundMessage')
  })

  it('opens only validated internal incident and request links on click', () => {
    const output = renderFirebaseWorker(source, {})
    const worker = loadWorker(output)
    const incidents = [
      '/alerts?incident=12345678-1234-4234-8234-123456789abc',
      '/system-alerts?incident=12345678-1234-4234-8234-123456789abc',
      '/blocks?tab=requests&request=12345678-1234-4234-8234-123456789abc',
    ]

    for (const url of incidents) {
      worker.click(url)
    }
    expect(worker.state.stopped).toBe(incidents.length)
    expect(worker.state.closed).toBe(incidents.length)
    expect(worker.opened).toEqual(
      incidents.map((url) => new URL(url, 'https://vidi.example.com').href),
    )
    expect(worker.waited).toHaveLength(incidents.length)
  })

  it('ignores external, unvalidated, and non-incident click targets', () => {
    const output = renderFirebaseWorker(source, {})
    const worker = loadWorker(output)
    for (const url of [
      undefined,
      '',
      'https://evil.example/alerts?incident=12345678-1234-4234-8234-123456789abc',
      '//evil.example/blocks?tab=requests&request=12345678-1234-4234-8234-123456789abc',
      '/alerts?incident=not-a-uuid',
      '/alerts?incident=12345678-1234-4234-8234-123456789abc&next=https://evil.example',
      '/blocks?tab=requests&request=12345678-1234-4234-8234-123456789abc/../evil',
    ]) {
      worker.click(url)
    }
    expect(worker.state.stopped).toBe(0)
    expect(worker.state.closed).toBe(0)
    expect(worker.opened).toEqual([])
    expect(worker.waited).toEqual([])
  })
})