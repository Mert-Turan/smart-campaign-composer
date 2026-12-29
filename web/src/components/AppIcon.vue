<script setup lang="ts">
// One icon family: 24px grid, 1.7px round strokes, always decorative beside a text label.
const paths = {
  sms: 'M5.5 4h13A1.5 1.5 0 0 1 20 5.5v10a1.5 1.5 0 0 1-1.5 1.5H9l-3.7 3a.8.8 0 0 1-1.3-.6V5.5A1.5 1.5 0 0 1 5.5 4ZM8 8.7h8M8 12.3h5',
  email: 'M4.5 5h15A1.5 1.5 0 0 1 21 6.5v11a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5v-11A1.5 1.5 0 0 1 4.5 5ZM3.5 7l8.5 6 8.5-6',
  arrow: 'M4.5 12h15M13.5 6l6 6-6 6',
  back: 'M19.5 12h-15M10.5 6l-6 6 6 6',
  document: 'M7 3h7l5 5v12a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM14 3v5h5M9.5 12.5h6M9.5 16.5h6',
  shield: 'M12 3l7.5 2.6V11c0 4.8-3 8.3-7.5 10-4.5-1.7-7.5-5.2-7.5-10V5.6L12 3ZM8.8 11.9l2.3 2.3 4.2-4.4',
  flask: 'M9 3h6M10 3v6.2L4.6 18.6A1.6 1.6 0 0 0 6 21h12a1.6 1.6 0 0 0 1.4-2.4L14 9.2V3M7.5 14.5h9',
  lines: 'M3.5 5h17M3.5 9.7h12.5M3.5 14.3h17M3.5 19h10',
  people: 'M9 11.2a3.7 3.7 0 1 0 0-7.4 3.7 3.7 0 0 0 0 7.4ZM2.5 20v-1.5A4.5 4.5 0 0 1 7 14h4a4.5 4.5 0 0 1 4.5 4.5V20M16 4a3.7 3.7 0 0 1 0 7M18.3 14.3a4.5 4.5 0 0 1 3.2 4.2V20',
  tag: 'M4 4h7.6l8.8 8.8a1.4 1.4 0 0 1 0 2l-5.6 5.6a1.4 1.4 0 0 1-2 0L4 11.6V4ZM8.2 8.2h.01',
  pencil: 'M4 20l1-4.5L16.2 4.3a1.7 1.7 0 0 1 2.4 0l1.1 1.1a1.7 1.7 0 0 1 0 2.4L8.5 19 4 20ZM14 6.5l3.5 3.5',
  check: 'M4.5 12.5l5 5 10-11',
  alert: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18ZM12 7.5v5.5M12 16.4h.01',
}
defineProps<{ name: keyof typeof paths }>()
</script>

<template>
  <svg class="icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><path :d="paths[name]" /></svg>
</template>
