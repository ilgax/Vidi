import {createApp} from 'vue'
import {createPinia} from 'pinia'
import * as Sentry from "@sentry/vue";
import './style.css'
import App from './App.vue'
import router from './router'
import {i18n} from './i18n'

const app = createApp(App)

// ── Sentry Initialization ───────────────────────────────────────────────────
const dsn = import.meta.env.VITE_SENTRY_DSN;

if (dsn) {
  Sentry.init({
    app,
    dsn: dsn,
    environment: import.meta.env.MODE,
    sendDefaultPii: true,
    integrations: [
      Sentry.browserTracingIntegration({ router }),
      Sentry.replayIntegration({
        maskAllText: true,
        blockAllMedia: true,
      }),
    ],
    tracesSampleRate: 1.0,
    replaysSessionSampleRate: 0.1,
    replaysOnErrorSampleRate: 1.0,
  });
}

app.use(createPinia())
app.use(router)
app.use(i18n)
app.mount('#app')
