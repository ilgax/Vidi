<template>
  <div class="workspace-navigation">
    <div class="sidebar-brand">
      <RouterLink to="/" class="brand-lockup" @click="emit('navigate')">
        <span class="brand-mark"><UiIcon name="eye" /></span>
        <span class="brand-name">Vidi</span>
        <span class="brand-tag">{{ $t('console.console') }}</span>
      </RouterLink>
      <button v-if="mobile" class="sidebar-icon-button" :aria-label="$t('app.close_navigation')" @click="emit('navigate')"><UiIcon name="close" /></button>
    </div>
    <div class="workspace-label"><span class="workspace-monogram">{{ $t('console.workspace_initial') }}</span><div><strong>{{ $t('console.workspace') }}</strong><span>{{ $t('app.roles.' + auth.effectiveRole) }}</span></div></div>
    <nav class="sidebar-nav" :aria-label="$t('console.navigation')">
      <template v-for="group in ['workspace', 'operations'] as const" :key="group">
        <div v-if="items.some(item => item.group === group)" class="nav-group">
          <p class="nav-group-label">{{ $t('console.' + group) }}</p>
          <RouterLink v-for="item in items.filter(item => item.group === group)" :key="item.path" :to="item.path" class="nav-link" :class="{ 'is-active': matchesNavigation(route.path, item.path) }" @click="emit('navigate')">
            <UiIcon :name="item.icon" /><span>{{ $t(item.label) }}</span><IncidentBadge v-if="item.audience" :audience="item.audience" />
          </RouterLink>
        </div>
      </template>
    </nav>
    <div class="sidebar-footer">
      <RouterLink to="/account" class="account-link" @click="emit('navigate')"><span class="user-avatar">{{ initials }}</span><span class="account-copy"><strong>{{ name }}</strong><span>{{ $t('app.account') }}</span></span><UiIcon name="chevron" /></RouterLink>
      <div class="sidebar-footer-actions"><span>{{ $t('console.control_center') }}</span><button class="sidebar-icon-button" @click="toggle" :title="$t(isDark ? 'app.switch_to_light' : 'app.switch_to_dark')" :aria-label="$t(isDark ? 'app.switch_to_light' : 'app.switch_to_dark')"><UiIcon :name="isDark ? 'sun' : 'moon'" /></button><button class="sidebar-icon-button" @click="logout" :title="$t('app.logout')" :aria-label="$t('app.logout')"><UiIcon name="logout" /></button></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useTheme } from '../composables/useTheme'
import { navigationForRole, matchesNavigation } from '../navigation'
import UiIcon from './UiIcon.vue'
import IncidentBadge from './IncidentBadge.vue'

defineProps<{ mobile?: boolean }>()
const emit = defineEmits<{ navigate: [] }>()
const auth = useAuthStore(), route = useRoute(), router = useRouter()
const { t } = useI18n()
const { isDark, toggle } = useTheme()
const items = computed(() => navigationForRole(auth.effectiveRole))
const name = computed(() => [auth.user?.name, auth.user?.surname].filter(Boolean).join(' ') || t('app.account'))
const initials = computed(() => name.value.split(' ').map(part => part[0]).slice(0, 2).join('').toLocaleUpperCase())
async function logout() {
  emit('navigate')
  await auth.logout()
  await router.push('/login')
}
</script>
