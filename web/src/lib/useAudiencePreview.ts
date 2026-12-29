import { onScopeDispose, readonly, ref, shallowRef, watch, type Ref } from 'vue'
import { previewAudience, type AudiencePreview, type Failure } from './audienceApi.ts'
import { briefProblem } from './brief.ts'

/**
 * Holds the validated result or error for the current brief. Any change to the brief
 * discards both and the request in flight, so neither can describe another text.
 */
export function useAudiencePreview(brief: Readonly<Ref<string>>, request = previewAudience) {
  const loading = ref(false)
  const failure = shallowRef<Failure | null>(null)
  const preview = shallowRef<AudiencePreview | null>(null)
  let current: AbortController | null = null

  async function analyze() {
    if (loading.value || briefProblem(brief.value)) return
    const controller = new AbortController()
    current = controller
    loading.value = true
    failure.value = null
    preview.value = null

    const outcome = await request(brief.value, controller.signal)
    if (current !== controller) return // cancelled or replaced meanwhile
    current = null
    loading.value = false
    if (outcome.ok) preview.value = outcome.preview
    else failure.value = outcome.failure
  }

  /** Stops the request in flight and drops the result or error. */
  function invalidate() {
    current?.abort()
    current = null
    loading.value = false
    failure.value = null
    preview.value = null
  }

  /** Shows a stored campaign's result. Set its brief first: a changed brief discards results. */
  function restore(stored: AudiencePreview) {
    current?.abort()
    current = null
    loading.value = false
    failure.value = null
    preview.value = stored // directly, so the drafts of the same campaign stay
  }

  watch(brief, invalidate, { flush: 'sync' })
  onScopeDispose(invalidate)

  return { loading: readonly(loading), failure, preview, analyze, invalidate, restore }
}
