/**
 * Firebase Cloud Messaging service worker — handles background push messages
 * (when the tab is closed or in the background).
 *
 * Configuration is injected by Vite from the same VITE_FIREBASE_* inputs
 * as the foreground app. Missing configuration disables messaging.
 */

// TODO: Self-host the Firebase SDK files to eliminate the supply-chain risk
// from loading external scripts via importScripts. The version is pinned
// (12.11.0) but gstatic.com could still serve compromised content.
// Register before Firebase installs its default click handler.
self.addEventListener('notificationclick', event => {
  const url = event.notification.data?.FCM_MSG?.data?.url
  if (typeof url !== 'string' || !/^\/(?:(?:alerts|system-alerts)\?incident=[0-9a-f-]{36}|blocks\?tab=requests&request=[0-9a-f-]{36})$/.test(url)) return
  event.stopImmediatePropagation()
  event.notification.close()
  event.waitUntil(self.clients.openWindow(new URL(url, self.location.origin).href))
})

const firebaseConfig = /* VIDI_FIREBASE_CONFIG */ null
if (firebaseConfig) {
  importScripts('https://www.gstatic.com/firebasejs/12.11.0/firebase-app-compat.js')
  importScripts('https://www.gstatic.com/firebasejs/12.11.0/firebase-messaging-compat.js')
  firebase.initializeApp(firebaseConfig)
  firebase.messaging()
}

// Background messages with a `notification` payload are displayed automatically
// by the browser — no handler needed. A handler here would show a second
// notification on top of the one the browser already shows.
