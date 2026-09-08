/**
 * Firebase Cloud Messaging service worker — handles background push messages
 * (when the tab is closed or in the background).
 *
 * SETUP: Replace the firebaseConfig object below with the values from your
 * Firebase project console (Project settings → Your apps → SDK setup).
 * These are public credentials — safe to commit.
 *
 * Also update the importScripts version to match the firebase package you installed.
 */

// TODO: Self-host the Firebase SDK files to eliminate the supply-chain risk
// from loading external scripts via importScripts. The version is pinned
// (12.11.0) but gstatic.com could still serve compromised content.
// Register before Firebase installs its default click handler.
self.addEventListener('notificationclick', event => {
  const url = event.notification.data?.FCM_MSG?.data?.url
  if (typeof url !== 'string' || !/^\/(alerts|system-alerts)\?incident=[0-9a-f-]{36}$/.test(url)) return
  event.stopImmediatePropagation()
  event.notification.close()
  event.waitUntil(self.clients.openWindow(new URL(url, self.location.origin).href))
})

importScripts('https://www.gstatic.com/firebasejs/12.11.0/firebase-app-compat.js')
importScripts('https://www.gstatic.com/firebasejs/12.11.0/firebase-messaging-compat.js')

firebase.initializeApp({
  apiKey: 'AIzaSyCxZ-8jNGDnsN1M4NPOIu4kTFC27Jz0EGE',               // VITE_FIREBASE_API_KEY
  authDomain: 'vidifirebase.firebaseapp.com',           // VITE_FIREBASE_AUTH_DOMAIN
  projectId: 'vidifirebase',            // VITE_FIREBASE_PROJECT_ID
  storageBucket: 'vidifirebase.firebasestorage.app',        // VITE_FIREBASE_STORAGE_BUCKET
  messagingSenderId: '768637156553',    // VITE_FIREBASE_MESSAGING_SENDER_ID
  appId: '1:768637156553:web:82ea2528a8d677d9d4e118',                // VITE_FIREBASE_APP_ID
})

// Background messages with a `notification` payload are displayed automatically
// by the browser — no handler needed. A handler here would show a second
// notification on top of the one the browser already shows.
