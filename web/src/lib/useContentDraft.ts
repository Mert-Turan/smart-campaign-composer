import { computed, onScopeDispose, readonly, ref, shallowRef, watch, type Ref } from 'vue'
import type { Failure, Problem } from './audienceApi.ts'
import { loadCampaign } from './campaignApi.ts'
import { contentFields, generateContent, saveContent, type Content, type ContentField, type Revision } from './contentApi.ts'

// After these the server may have stored the draft anyway.
const unfinished = ['interrupted', 'network', 'service_unavailable', 'generation_superseded', 'content_unavailable']

const empty = (): Content => ({ greeting: '', neutral_greeting: '', sms_body: '', email_subject: '', email_body: '' })

/**
 * Holds the drafts of one campaign. Streamed text lives apart from the marketer's
 * draft and replaces it only after the backend stored a complete, valid revision, so a
 * failed or cancelled generation leaves the draft as it was. Another campaign discards all.
 *
 * The server may hold a revision this page has not seen: another tab saved one, or a
 * draft was stored just before its cancellation arrived. It is then offered as `newer`
 * and nothing can be saved or generated over it until the marketer decided. The check
 * after a cancellation can still be too early, but saving and approving name the
 * revision they are based on, so the backend refuses them in that case.
 */
export function useContentDraft(campaignId: Readonly<Ref<string | undefined>>, api = { generateContent, saveContent, loadCampaign }) {
  const generating = ref(false)
  const saving = ref(false)
  const writing = ref<ContentField | null>(null)
  const streamed = ref(empty())
  const draft = ref(empty())
  const saved = shallowRef<Revision | null>(null)
  const failure = shallowRef<Failure | null>(null)
  const problems = ref<Problem[]>([])
  const savedEdits = ref(false)
  const newer = shallowRef<{ revision: Revision; cause: 'changed' | 'finished' } | null>(null)
  let current: AbortController | null = null

  const dirty = computed(() => saved.value !== null && contentFields.some((field) => draft.value[field] !== saved.value!.content[field]))

  function begin() {
    current = new AbortController()
    failure.value = null
    problems.value = []
    return current
  }

  /** Shows a stored revision as the draft. */
  function adopt(revision: Revision) {
    newer.value = null
    saved.value = revision
    draft.value = { ...revision.content }
    savedEdits.value = revision.revision > 1 // it may contain edits, so ask before replacing it
  }

  async function reconcile(cause: 'changed' | 'finished') {
    const id = campaignId.value
    if (!id) return
    const outcome = await api.loadCampaign(id, new AbortController().signal)
    if (campaignId.value !== id || current || !outcome.ok) return
    const { state, content: latest } = outcome.campaign
    if (state !== 'draft') {
      failure.value = { code: 'campaign_approved' }
    } else if (latest && latest.revision > (saved.value?.revision ?? 0)) {
      failure.value = null
      newer.value = { revision: latest, cause }
    }
  }

  /** Reports a stored revision this page has not shown yet. */
  function offer(revision: Revision) {
    newer.value = { revision, cause: 'changed' }
  }

  /** The marketer's decision. Keeping their own text still needs a save to replace the newer one. */
  function resolve(choice: 'newer' | 'mine') {
    if (!newer.value) return
    const { revision } = newer.value
    if (choice === 'newer') adopt(revision)
    else if (saved.value) {
      saved.value = revision
      newer.value = null
      savedEdits.value = true
    }
  }

  async function generate() {
    const id = campaignId.value
    if (!id || current || (newer.value && saved.value)) return
    const controller = begin()
    newer.value = null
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
      adopt(outcome.revision)
      savedEdits.value = false
    } else {
      failure.value = outcome.failure
      if (outcome.failure.code === 'content_changed') await reconcile('changed')
      else if (unfinished.includes(outcome.failure.code)) await reconcile('finished')
    }
  }

  async function save() {
    const id = campaignId.value
    if (!id || current || !saved.value || !dirty.value || newer.value) return
    const controller = begin()
    saving.value = true
    const outcome = await api.saveContent(id, saved.value.revision, { ...draft.value }, controller.signal)
    if (current !== controller) return
    stop()
    if (outcome.ok) {
      saved.value = outcome.revision // typing may have continued, so the draft stays as it is
      savedEdits.value = true
      return
    }
    failure.value = outcome.failure
    problems.value = outcome.failure.problems ?? []
    if (outcome.failure.code === 'content_changed') await reconcile('changed')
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

  function cancel() {
    if (!generating.value) return
    stop()
    void reconcile('finished')
  }

  function reset() {
    stop()
    newer.value = null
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
    newer,
    dirty,
    /** The drafts contain the marketer's own work, saved or not. */
    edited: computed(() => dirty.value || savedEdits.value),
    generate,
    save,
    edit,
    cancel,
    adopt,
    offer,
    resolve,
  }
}
