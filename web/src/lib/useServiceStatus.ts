import { onMounted, onUnmounted, readonly, ref } from 'vue'

const RETRY_MS = 10_000

const modes: Record<string, string> = { mock: 'Mock mode', claude: 'Live model' }

/**
 * Checks readiness when the page opens and, only while it fails, every ten seconds.
 * Then it asks once which language model is in use. The label stays empty until that is known.
 */
export function useServiceStatus() {
  const unavailable = ref(false)
  const mode = ref('')
  let timer: number | undefined
  let stopped = false

  async function check() {
    let ready = false
    try {
      ready = (await fetch('/api/readyz', { signal: AbortSignal.timeout(5000) })).ok
      if (ready) {
        const { model } = await (await fetch('/api/mode', { signal: AbortSignal.timeout(5000) })).json()
        mode.value = modes[model] ?? ''
      }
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
  return { unavailable: readonly(unavailable), mode: readonly(mode) }
}
