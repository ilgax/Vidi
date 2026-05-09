import "./instrument";
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import * as Sentry from "@sentry/vue";
import './style.css'
import App from './App.vue'
import router from './router'

const app = createApp(App).use(createPinia()).use(router);

// Pass Vue app instance to Sentry for component tracking + error boundaries
Sentry.init({ app });

app.mount('#app')
