<template>
  <div v-if="showNav" class="flex h-screen bg-gray-50">
    <!-- Sidebar -->
    <aside class="w-48 bg-white border-r border-gray-200 flex flex-col shrink-0">
      <div class="px-4 py-4 border-b border-gray-200">
        <span class="font-semibold text-gray-800 tracking-tight">MiHRu</span>
      </div>
      <nav class="flex-1 px-2 py-3 space-y-1">
        <RouterLink to="/" class="nav-link">Students</RouterLink>
        <RouterLink to="/alerts" class="nav-link">Alerts</RouterLink>
        <RouterLink to="/blocks" class="nav-link">Blocks</RouterLink>
      </nav>
      <div class="px-4 py-3 border-t border-gray-200 text-xs text-gray-500">
        <span class="block truncate">{{ auth.user?.email }}</span>
        <RouterLink to="/account" class="block mt-2 text-gray-500 hover:text-gray-800">Account</RouterLink>
        <button @click="handleLogout" class="block mt-2 text-red-500 hover:text-red-700">
          Log out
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

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()

const showNav = computed(() => route.meta.public !== true && !!auth.user)

function handleLogout() {
  auth.logout()
  router.push('/login')
}
</script>

<style scoped>
@reference "tailwindcss";
.nav-link {
  @apply block px-3 py-2 rounded text-sm text-gray-600 hover:bg-gray-100 hover:text-gray-900;
}
:deep(.nav-link.router-link-active) {
  @apply bg-gray-100 text-gray-900 font-medium;
}
</style>
