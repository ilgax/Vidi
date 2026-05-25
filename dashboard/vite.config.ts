import {defineConfig} from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  server: {
    proxy: {
      '/api/teacher/devices': 'http://localhost:8002',
      '/api/teacher/blocks': 'http://localhost:8002',
      '/api/teacher/alerts': 'http://localhost:8002',
      '/api/teacher/maintenance': 'http://localhost:8002',
      '/api/ws': {
        target: 'http://localhost:8002',
        ws: true,
      },
      '/api': 'http://localhost:8001',
    },
  },
})
