/**
 * Firebase Cloud Messaging — browser-side token registration.
 *
 * Required .env variables (create dashboard/.env.local):
 *   VITE_FIREBASE_API_KEY
 *   VITE_FIREBASE_AUTH_DOMAIN
 *   VITE_FIREBASE_PROJECT_ID
 *   VITE_FIREBASE_STORAGE_BUCKET
 *   VITE_FIREBASE_MESSAGING_SENDER_ID
 *   VITE_FIREBASE_APP_ID
 *   VITE_FIREBASE_VAPID_KEY   ← Web Push certificate key from Firebase console
 *
 * If any of these are missing the module silently disables itself.
 */

import { initializeApp, type FirebaseApp } from '@firebase/app'
import { deleteToken, getMessaging, getToken, onMessage, type Messaging } from '@firebase/messaging'

const {
  VITE_FIREBASE_API_KEY,
  VITE_FIREBASE_PROJECT_ID,
  VITE_FIREBASE_MESSAGING_SENDER_ID,
  VITE_FIREBASE_APP_ID,
  VITE_FIREBASE_VAPID_KEY,
} = import.meta.env

const configured = Boolean(
  VITE_FIREBASE_API_KEY &&
  VITE_FIREBASE_PROJECT_ID &&
  VITE_FIREBASE_MESSAGING_SENDER_ID &&
  VITE_FIREBASE_APP_ID &&
  VITE_FIREBASE_VAPID_KEY,
)

let app: FirebaseApp | null = null
let messaging: Messaging | null = null

if (configured) {
  try {
    app = initializeApp({
      apiKey: VITE_FIREBASE_API_KEY,
      authDomain: import.meta.env.VITE_FIREBASE_AUTH_DOMAIN,
      projectId: VITE_FIREBASE_PROJECT_ID,
      storageBucket: import.meta.env.VITE_FIREBASE_STORAGE_BUCKET,
      messagingSenderId: VITE_FIREBASE_MESSAGING_SENDER_ID,
      appId: VITE_FIREBASE_APP_ID,
    })
    messaging = getMessaging(app)
  } catch (e) {
    console.error('[FCM] Firebase init error:', e)
  }
}

/**
 * Request notification permission and return the FCM registration token.
 * Returns null if FCM is not configured, permission is denied, or anything fails.
 */
export async function requestFcmToken(): Promise<string | null> {
  if (!messaging || !VITE_FIREBASE_VAPID_KEY) return null

  try {
    const permission = await Notification.requestPermission()
    if (permission !== 'granted') return null

    return await getToken(messaging, { vapidKey: VITE_FIREBASE_VAPID_KEY })
  } catch (e) {
    console.warn('[FCM] token request failed:', e)
    return null
  }
}

/**
 * Delete this browser's Firebase registration and underlying push subscription.
 * This is intentionally independent of backend unregistration so a logout can
 * stop future browser delivery even when the server is temporarily unreachable.
 */
export async function revokeFcmToken(): Promise<void> {
  if (!messaging) return
  try {
    await deleteToken(messaging)
  } catch (e) {
    console.warn('[FCM] failed to delete local Firebase registration:', e)
  }
}

/**
 * Register a foreground message handler. FCM only delivers foreground messages
 * when the tab is active; background messages go to the service worker.
 */
export interface ForegroundMessagePayload {
  notification?: { title?: string; body?: string }
  data?: Record<string, string>
}

export function onForegroundMessage(handler: (payload: ForegroundMessagePayload) => void): void {
  if (!messaging) return
  onMessage(messaging, handler)
}
