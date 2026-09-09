import {defineConfig, loadEnv} from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import {firebaseWorkerPlugin} from './firebaseWorker'

export default defineConfig(({mode}) => {
  const env = loadEnv(mode, process.cwd(), '')
  const gateway = env.VIDI_DEV_GATEWAY_URL || 'http://localhost:8000'

  return {
    plugins: [vue(), tailwindcss(), firebaseWorkerPlugin(env)],
    server: {
      watch: {
        usePolling: env.VIDI_DEV_POLLING === 'true',
        interval: 250,
      },
      proxy: {
        '/api/ws': {
          target: gateway,
          ws: true,
        },
        '/api': gateway,
      },
    },
  }
})
