<template>
  <div v-if="showNav" class="flex h-screen bg-gray-50 dark:bg-gray-900">
    <!-- Sidebar -->
    <aside class="w-48 bg-white dark:bg-gray-800 border-r border-gray-200 dark:border-gray-700 flex flex-col shrink-0">
      <div class="px-4 py-4 border-b border-gray-200 dark:border-gray-700">
        <span class="font-semibold text-gray-800 dark:text-gray-100 tracking-tight">MiHRu</span>
      </div>
      <nav class="flex-1 px-2 py-3 space-y-1">
        <RouterLink to="/" class="nav-link">Students</RouterLink>
        <RouterLink to="/alerts" class="nav-link">Alerts</RouterLink>
        <RouterLink to="/blocks" class="nav-link">Blocks</RouterLink>
      </nav>
      <div class="px-4 py-3 border-t border-gray-200 dark:border-gray-700 text-xs text-gray-500 dark:text-gray-400">
        <span class="block truncate">{{ auth.user?.email }}</span>
        <RouterLink to="/account" class="block mt-2 text-gray-500 dark:text-gray-400 hover:text-gray-800 dark:hover:text-gray-100">Account</RouterLink>
        <button @click="handleLogout" class="block mt-2 text-red-500 hover:text-red-700 dark:hover:text-red-400">
          Log out
        </button>
        <button
          @click="toggle"
          class="flex items-center gap-1.5 mt-3 text-gray-400 dark:text-gray-500 hover:text-gray-700 dark:hover:text-gray-300"
        >
          <!-- Sun icon (shown in dark mode — click to go light) -->
          <svg v-if="isDark" xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="12" cy="12" r="4"/>
            <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/>
          </svg>
          <!-- Moon icon (shown in light mode — click to go dark) -->
          <svg v-else xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/>
          </svg>
          {{ isDark ? 'Light mode' : 'Dark mode' }}
        </button>
      </div>
    </aside>

    <!-- Main content -->
    <main class="flex-1 overflow-y-auto p-6">
      <RouterView />
    </main>
  </div>

  <!-- No nav on login page -->
  <RouterView v-else />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from './stores/auth'
import { useTheme } from './composables/useTheme'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const { isDark, toggle } = useTheme()

const showNav = computed(() => route.meta.public !== true && !!auth.user)

function handleLogout() {
  auth.logout()
  router.push('/login')
}
</script>

<style scoped>
@reference "tailwindcss";
.nav-link {
  @apply block px-3 py-2 rounded text-sm text-gray-600 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 hover:text-gray-900 dark:hover:text-gray-100;
}
:deep(.nav-link.router-link-active) {
  @apply bg-gray-100 dark:bg-gray-700 text-gray-900 dark:text-gray-100 font-medium;
}
</style>
