import { onMounted, onUnmounted, readonly, ref } from 'vue'

const RETRY_MS = 10_000

/** Checks readiness when the page opens and, only while it fails, every ten seconds. */
export function useServiceStatus() {
  const unavailable = ref(false)
  let timer: number | undefined
  let stopped = false

  async function check() {
    let ready = false
    try {
      ready = (await fetch('/api/readyz', { signal: AbortSignal.timeout(5000) })).ok
    } catch {
      // Unreachable or timed out.
    }
    if (stopped) return
    unavailable.value = !ready
    if (!ready) timer = window.setTimeout(check, RETRY_MS)
  }

  onMounted(check)
  onUnmounted(() => {
    stopped = true
    window.clearTimeout(timer)
  })
  return readonly(unavailable)
}
