<template>
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" class="ui-icon">
    <path v-for="(path, index) in paths[name] ?? paths.grid" :key="index" :d="path" />
  </svg>
</template>

<script setup lang="ts">
defineProps<{ name: string }>()
const paths: Record<string, string[]> = {
  more: ['M5 11a1 1 0 1 1 0 2 1 1 0 0 1 0-2M12 11a1 1 0 1 1 0 2 1 1 0 0 1 0-2M19 11a1 1 0 1 1 0 2 1 1 0 0 1 0-2'],
  eye: ['M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z', 'M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0'],
  grid: ['M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z'],
  people: ['M15 7a3 3 0 1 1-6 0 3 3 0 0 1 6 0', 'M5 21v-2a7 7 0 0 1 14 0v2M19 4a3 3 0 0 1 0 6M21 14a5 5 0 0 1 2 4'],
  info: ['M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0', 'M12 11v5M12 8h.01'],
  bell: ['M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4'],
  key: ['M14 8a5 5 0 1 1-3 4L3 20H1v-4l7-7', 'M16 5h.01'],
  enroll: ['M3 3h6v6H3zM15 3h6v6h-6zM3 15h6v6H3z', 'M15 15h2v2h-2zM21 15v6h-6M3 12h3m6-9v3m0 6h3m-3 6v3'],
  shield: ['M12 2 3 6v6c0 5 9 10 9 10s9-5 9-10V6l-9-4Z', 'm8 12 3 3 5-6'],
  pulse: ['M2 12h5l3-8 4 16 3-8h5'],
  server: ['M3 3h18v7H3zM3 14h18v7H3zM7 6.5h.01M7 17.5h.01M15 6.5h3M15 17.5h3'],
  chart: ['M3 3v18h18M8 13v4M13 9v8M18 5v12'],
  archive: ['M3 3h18v5H3zM5 8v13h14V8M10 12h4'],
  download: ['M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5'],
  tool: ['M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94Z'],
  'panel-close': ['M4 3h16a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM9 3v18', 'm16 9-3 3 3 3'],
  'panel-open': ['M4 3h16a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM9 3v18', 'm14 9 3 3-3 3'],
  'network-off': ['M2 2l20 20M8.5 16.5a5 5 0 0 1 7 0M12 20h.01M5 12.5a10 10 0 0 1 4-2.1m5-.2a10 10 0 0 1 5 2.3M2 8.5a15 15 0 0 1 4-2.7m4-1a15 15 0 0 1 12 3.7'],
  switch: ['M3 7h17l-4-4M21 17H4l4 4'],
  search: ['M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0m-2 5 6 6'],
  arrow: ['M5 12h14m-5-5 5 5-5 5'],
  chevron: ['m9 5 7 7-7 7'],
  close: ['m6 6 12 12M6 18 18 6'],
  menu: ['M4 6h16M4 12h16M4 18h16'],
  moon: ['M21 13a9 9 0 1 1-10-10 7 7 0 0 0 10 10Z'],
  sun: ['M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1'],
  logout: ['M9 4H3v16h6M9 12h12m-4-4 4 4-4 4'],
  plus: ['M12 5v14M5 12h14'],
  image: ['M4 4h16a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1Z', 'M10 9.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0', 'm21 15-5-5L5 20'],
  device: ['M7 2h10a2 2 0 0 1 2 2v16a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2ZM10 18h4'],
  check: ['m5 12 4 4L19 6'],
  filter: ['M4 7h16M7 12h10M10 17h4'],
  globe: ['M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M3 12h18M12 3c5 5 5 13 0 18-5-5-5-13 0-18'],
}
</script>
