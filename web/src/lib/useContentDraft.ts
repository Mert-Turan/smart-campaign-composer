import { computed, onScopeDispose, readonly, ref, shallowRef, watch, type Ref } from 'vue'
import type { Failure, Problem } from './audienceApi.ts'
import { contentFields, generateContent, saveContent, type Content, type ContentField, type Revision } from './contentApi.ts'

const empty = (): Content => ({ greeting: '', neutral_greeting: '', sms_body: '', email_subject: '', email_body: '' })

/**
 * Holds the drafts of one campaign. Streamed text lives apart from the marketer's
 * draft and replaces it only after the backend stored a complete, valid revision, so a
 * failed or cancelled generation leaves the draft as it was. Another campaign discards all.
 */
export function useContentDraft(campaignId: Readonly<Ref<string | undefined>>, api = { generateContent, saveContent }) {
  const generating = ref(false)
  const saving = ref(false)
  const writing = ref<ContentField | null>(null)
  const streamed = ref(empty())
  const draft = ref(empty())
  const saved = shallowRef<Revision | null>(null)
  const failure = shallowRef<Failure | null>(null)
  const problems = ref<Problem[]>([])
  const savedEdits = ref(false)
  let base = 0
  let current: AbortController | null = null

  const dirty = computed(() => saved.value !== null && contentFields.some((field) => draft.value[field] !== saved.value!.content[field]))

  function begin() {
    current = new AbortController()
    failure.value = null
    problems.value = []
    return current
  }
  function accept(revision: Revision) {
    saved.value = revision
    base = revision.revision
  }

  async function generate() {
    const id = campaignId.value
    if (!id || current) return
    const controller = begin()
    generating.value = true
    streamed.value = empty()
    const outcome = await api.generateContent(
      id,
      (field, text) => {
        if (current !== controller) return
        writing.value = field
        streamed.value[field] += text
      },
      controller.signal,
    )
    if (current !== controller) return // cancelled, or another campaign
    stop()
    if (outcome.ok) {
      accept(outcome.revision)
      draft.value = { ...outcome.revision.content }
      savedEdits.value = false
    } else {
      failure.value = outcome.failure
    }
  }

  async function save() {
    const id = campaignId.value
    if (!id || current || !dirty.value) return
    const controller = begin()
    saving.value = true
    const outcome = await api.saveContent(id, base, { ...draft.value }, controller.signal)
    if (current !== controller) return
    stop()
    if (outcome.ok) {
      accept(outcome.revision) // typing may have continued, so the draft stays as it is
      savedEdits.value = true
      return
    }
    failure.value = outcome.failure
    problems.value = outcome.failure.problems ?? []
    // Saving again is then a deliberate choice to replace the newer revision.
    if (outcome.failure.code === 'content_changed' && outcome.failure.revision) base = outcome.failure.revision
  }

  function edit(field: ContentField, text: string) {
    if (generating.value || !saved.value) return
    draft.value[field] = text
    // The greeting counts towards the length of both bodies.
    problems.value = problems.value.filter((p) => p.field !== field && !(field === 'neutral_greeting' && p.field.endsWith('_body')))
    if (failure.value?.code === 'invalid_content' && !problems.value.length) failure.value = null
  }

  function stop() {
    current?.abort()
    current = null
    generating.value = false
    saving.value = false
    writing.value = null
  }

  function reset() {
    stop()
    draft.value = empty()
    saved.value = null
    failure.value = null
    problems.value = []
    savedEdits.value = false
  }

  watch(campaignId, reset, { flush: 'sync' })
  onScopeDispose(stop)

  return {
    /** Provisional while generating, otherwise the marketer's draft. */
    content: computed(() => (generating.value ? streamed.value : draft.value)),
    generating: readonly(generating),
    saving: readonly(saving),
    writing: readonly(writing),
    saved,
    failure,
    problems,
    dirty,
    /** The drafts contain the marketer's own work, saved or not. */
    edited: computed(() => dirty.value || savedEdits.value),
    generate,
    save,
    edit,
    cancel: stop,
  }
}
