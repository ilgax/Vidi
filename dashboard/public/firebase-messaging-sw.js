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

importScripts('https://www.gstatic.com/firebasejs/12.11.0/firebase-app-compat.js')
importScripts('https://www.gstatic.com/firebasejs/12.11.0/firebase-messaging-compat.js')

firebase.initializeApp({
  apiKey: 'AIzaSyCxZ-8jNGDnsN1M4NPOIu4kTFC27Jz0EGE',               // VITE_FIREBASE_API_KEY
  authDomain: 'mihrufirebase.firebaseapp.com',           // VITE_FIREBASE_AUTH_DOMAIN
  projectId: 'mihrufirebase',            // VITE_FIREBASE_PROJECT_ID
  storageBucket: 'mihrufirebase.firebasestorage.app',        // VITE_FIREBASE_STORAGE_BUCKET
  messagingSenderId: '768637156553',    // VITE_FIREBASE_MESSAGING_SENDER_ID
  appId: '1:768637156553:web:82ea2528a8d677d9d4e118',                // VITE_FIREBASE_APP_ID
})

const messaging = firebase.messaging()

// Background messages with a `notification` payload are displayed automatically
// by the browser — no handler needed. A handler here would show a second
// notification on top of the one the browser already shows.
