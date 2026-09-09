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
    <nav class="sidebar-nav" :aria-label="$t('console.navigation')">
      <template v-for="group in ['workspace', 'operations'] as const" :key="group">
        <div v-if="items.some(item => item.group === group)" class="nav-group">
          <p v-if="group === 'operations'" class="nav-group-label">{{ $t('console.' + group) }}</p>
          <RouterLink v-for="item in items.filter(item => item.group === group)" :key="item.path" :to="item.path" class="nav-link" :class="{ 'is-active': matchesNavigation(route.path, item.path) }" @click="emit('navigate')">
            <UiIcon :name="item.icon" /><span>{{ $t(item.label) }}</span><IncidentBadge v-if="item.audience" :audience="item.audience" />
          </RouterLink>
        </div>
      </template>
    </nav>
    <div class="sidebar-footer">
      <RouterLink to="/account" class="account-link" @click="emit('navigate')"><span class="user-avatar">{{ initials }}</span><span class="account-copy"><strong>{{ name }}</strong><span>{{ $t('app.account') }}</span></span><UiIcon name="chevron" /></RouterLink>
      <div class="sidebar-footer-actions">
        <button v-if="!mobile" ref="collapseToggle" class="sidebar-icon-button" :aria-label="$t('app.hide_sidebar')" :title="$t('app.hide_sidebar')" aria-controls="desktop-navigation" :aria-expanded="true" @click="emit('collapse')"><UiIcon name="panel-close" /></button>
        <button class="sidebar-icon-button" :aria-label="$t('console.search_pages')" :title="$t('console.search_pages')" aria-haspopup="dialog" @click="emit('search')"><UiIcon name="search" /></button>
        <button class="sidebar-icon-button" @click="toggle" :title="$t(isDark ? 'app.switch_to_light' : 'app.switch_to_dark')" :aria-label="$t(isDark ? 'app.switch_to_light' : 'app.switch_to_dark')"><UiIcon :name="isDark ? 'sun' : 'moon'" /></button>
        <div v-if="ws.status === 'disconnected'" class="sidebar-connection" role="status"><span :title="$t('app.disconnected')"><UiIcon name="network-off" /><span class="sr-only">{{ $t('app.disconnected') }}</span></span><button :disabled="!auth.token" class="sidebar-reconnect" @click="auth.token && ws.connect(auth.token)">{{ $t('app.reconnect') }}</button></div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useWsStore } from '../stores/ws'
import { useTheme } from '../composables/useTheme'
import { navigationForRole, matchesNavigation } from '../navigation'
import UiIcon from './UiIcon.vue'
import IncidentBadge from './IncidentBadge.vue'

defineProps<{ mobile?: boolean }>()
const emit = defineEmits<{ navigate: []; collapse: []; search: [] }>()
const ws = useWsStore()
const collapseToggle = ref<HTMLButtonElement>()
defineExpose({focusToggle: () => collapseToggle.value?.focus({preventScroll: true})})
const auth = useAuthStore(), route = useRoute()
const { t } = useI18n()
const { isDark, toggle } = useTheme()
const items = computed(() => navigationForRole(auth.effectiveRole))
const name = computed(() => [auth.user?.name, auth.user?.surname].filter(Boolean).join(' ') || t('app.account'))
const initials = computed(() => name.value.split(' ').map(part => part[0]).slice(0, 2).join('').toLocaleUpperCase())
</script>
