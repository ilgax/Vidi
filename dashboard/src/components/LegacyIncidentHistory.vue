<template>
  <details class="card p-4" @toggle="onToggle">
    <summary class="cursor-pointer text-sm text-slate-500">
      {{ $t('incidents.legacy') }}
    </summary>
    <p v-if="error" class="text-sm text-rose-600">
      {{ $t('incidents.error') }}
    </p>
    <ul class="divide-y divide-slate-100 dark:divide-slate-800">
      <li v-for="item in items" :key="item.id" class="py-3 text-sm">
        <p>{{ item.student_name }} · {{ item.device_name }}</p>
        <p class="text-slate-500">
          {{
            $te(`alerts.types.${item.type}`)
              ? $t(`alerts.types.${item.type}`)
              : $t('incidents.legacy')
          }}
          · {{ new Date(item.triggered_at).toLocaleString() }}
        </p>
      </li>
    </ul>
    <div class="flex gap-2 mt-3">
      <button
        class="btn-secondary"
        :disabled="offset === 0"
        @click="changePage(-50)"
      >
        {{ $t('incidents.previous') }}</button
      ><button class="btn-secondary" :disabled="!more" @click="changePage(50)">
        {{ $t('incidents.next') }}
      </button>
    </div>
  </details>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import api from '../api'
const items = ref<
    {
      id: string
      type: string
      student_name: string
      device_name: string
      triggered_at: string
    }[]
  >([]),
  offset = ref(0),
  more = ref(false),
  error = ref(false)
function changePage(delta: number) {
  offset.value = Math.max(0, offset.value + delta)
  void load()
}
async function load() {
  try {
    const data = (
      await api.get('/teacher/incidents/legacy', {
        params: { offset: offset.value },
      })
    ).data.data
    items.value = data.items
    more.value = data.has_more
  } catch {
    error.value = true
  }
}
function onToggle(e: Event) {
  if ((e.target as HTMLDetailsElement).open) void load()
}
</script>
