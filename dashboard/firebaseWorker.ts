import {readFileSync, writeFileSync} from 'node:fs'
import {resolve} from 'node:path'
import type {Plugin} from 'vite'

const marker = '/* VIDI_FIREBASE_CONFIG */ null'

export function renderFirebaseWorker(source: string, env: Record<string, string>): string {
  const keys = {
    apiKey: 'VITE_FIREBASE_API_KEY',
    authDomain: 'VITE_FIREBASE_AUTH_DOMAIN',
    projectId: 'VITE_FIREBASE_PROJECT_ID',
    storageBucket: 'VITE_FIREBASE_STORAGE_BUCKET',
    messagingSenderId: 'VITE_FIREBASE_MESSAGING_SENDER_ID',
    appId: 'VITE_FIREBASE_APP_ID',
  }
  const configured = ['VITE_FIREBASE_API_KEY', 'VITE_FIREBASE_PROJECT_ID',
    'VITE_FIREBASE_MESSAGING_SENDER_ID', 'VITE_FIREBASE_APP_ID', 'VITE_FIREBASE_VAPID_KEY']
    .every(key => Boolean(env[key]))
  const config = configured
    ? Object.fromEntries(Object.entries(keys).map(([key, value]) => [key, env[value] || '']))
    : null
  if (!source.includes(marker)) throw new Error('Firebase worker configuration marker is missing')
  return source.replace(marker, () => JSON.stringify(config))
}

export function firebaseWorkerPlugin(env: Record<string, string>): Plugin {
  let root = process.cwd()
  let outDir = 'dist'
  const render = () => renderFirebaseWorker(readFileSync(resolve(root, 'public/firebase-messaging-sw.js'), 'utf8'), env)
  return {
    name: 'vidi-firebase-worker',
    configResolved(config) { root = config.root; outDir = config.build.outDir },
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        if (req.url?.split('?')[0] !== '/firebase-messaging-sw.js') return next()
        res.setHeader('Content-Type', 'application/javascript')
        res.setHeader('Cache-Control', 'no-store')
        res.end(render())
      })
    },
    writeBundle() { writeFileSync(resolve(root, outDir, 'firebase-messaging-sw.js'), render()) },
  }
}
