import {defineConfig} from 'vitest/config'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  test: {
    environment: 'node',
    include: ['src/**/*.test.ts'],
    // Production builds set VITE_VIDI_ORIGIN/VITE_PASSKEY_ORIGIN for the real
    // bundle; unit tests must keep deterministic unset defaults and opt in
    // per test with vi.stubEnv.
    env: {
      VITE_VIDI_ORIGIN: '',
      VITE_PASSKEY_ORIGIN: '',
    },
  },
})
