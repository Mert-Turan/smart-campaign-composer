<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'

type State = 'checking' | 'ready' | 'not_ready' | 'unreachable'

const messages: Record<State, string> = {
  checking: 'Checking the backend…',
  ready: 'Backend ready. The API is connected to the database.',
  not_ready: 'Backend not ready. The API is running but cannot reach the database.',
  unreachable: 'Backend unreachable. The API did not respond.',
}

const state = ref<State>('checking')
const checkedAt = ref('')
let timer: number | undefined
let stopped = false

async function check() {
  try {
    const res = await fetch('/api/readyz', { signal: AbortSignal.timeout(5000) })
    const body: { status?: string } = await res.json()
    if (res.ok && body.status === 'ready') state.value = 'ready'
    else state.value = body.status === 'not_ready' ? 'not_ready' : 'unreachable'
  } catch {
    // Network failure, timeout, or a proxy error page instead of JSON.
    state.value = 'unreachable'
  }
  checkedAt.value = new Date().toLocaleTimeString()
  if (!stopped) timer = window.setTimeout(check, 5000)
}

onMounted(check)
onUnmounted(() => {
  stopped = true
  window.clearTimeout(timer)
})
</script>

<template>
  <main>
    <h1>Smart Campaign Composer</h1>
    <p role="status" :class="['status', state]">{{ messages[state] }}</p>
    <p v-if="checkedAt" class="checked">Last checked {{ checkedAt }}</p>
  </main>
</template>

<style>
body {
  margin: 0;
  font: 16px/1.5 system-ui, sans-serif;
  color: #1c2330;
  background: #f6f7f9;
}
main {
  max-width: 40rem;
  margin: 4rem auto;
  padding: 0 1rem;
}
.status {
  padding: 0.75rem 1rem;
  border: 1px solid #b8c0cc;
  border-radius: 6px;
  background: #fff;
}
.status.ready {
  border-color: #2e7d4f;
  background: #eaf6ee;
}
.status.not_ready,
.status.unreachable {
  border-color: #b3382c;
  background: #fcedeb;
}
.checked {
  font-size: 0.875rem;
  color: #566072;
}
</style>
