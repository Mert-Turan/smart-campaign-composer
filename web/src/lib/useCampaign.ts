import { computed, onScopeDispose, readonly, ref, shallowRef } from 'vue'
import type { Failure } from './audienceApi.ts'
import { openApprovals, type Intent } from './approvalStore.ts'
import { approveCampaign, followProgress, loadCampaign, pending, refreshAudience, type Campaign, type CampaignOutcome } from './campaignApi.ts'

type Loading = 'loading' | 'refreshing'
type Undecided = 'approving' | 'checking'

/** An approval the marketer gave in this tab, and what is known about it. */
export interface Approval extends Intent {
  phase: Undecided | 'approved' | 'already_approved' | 'refused' | 'unconfirmed' | 'unknown'
}

// Only these answers prove that an approval changed nothing. After anything else, a
// timeout or a gateway error for example, it may have been stored.
const refusals = ['invalid_request', 'campaign_not_found', 'content_missing', 'content_changed', 'invalid_content', 'audience_changed', 'audience_empty', 'campaign_approved']

const CHECKS_MS = [0, 1000, 3000]
const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

/**
 * The stored campaign under review and its live progress. Everything shown comes from
 * the backend. An approval names exactly the revision and audience on the screen.
 *
 * An approval cannot be taken back, so it does not belong to the view: leaving the page
 * neither cancels nor hides it. `approvals` keeps it until the backend's answer is known.
 */
export function useCampaign(api = { approveCampaign, followProgress, loadCampaign, refreshAudience, pause }, store = openApprovals()) {
  const campaign = shallowRef<Campaign | null>(null)
  const failure = shallowRef<Failure | null>(null)
  const loading = ref<Loading | null>(null)
  const approvals = shallowRef<Approval[]>([])
  const refreshed = ref(false)
  const lost = ref(false)
  /** When the server last confirmed the counts. */
  const updatedAt = shallowRef<Date | null>(null)
  let current: AbortController | null = null
  let unfollow: (() => void) | undefined

  /** Whether an approval of this campaign still waits for its result. */
  function undecided(id?: string | null): Undecided | null {
    const phase = approvals.value.find((a) => a.id === id)?.phase
    return phase === 'approving' || phase === 'checking' ? phase : null
  }
  const busy = computed(() => undecided(campaign.value?.campaign_id) ?? loading.value)

  async function run(kind: Loading, request: (signal: AbortSignal) => Promise<CampaignOutcome>): Promise<Campaign | null> {
    if (current) return null
    const controller = new AbortController()
    current = controller
    loading.value = kind
    failure.value = null
    const outcome = await request(controller.signal)
    if (current !== controller) return null
    current = null
    loading.value = null
    if (!outcome.ok) {
      failure.value = outcome.failure
      return null
    }
    refreshed.value = kind === 'refreshing'
    show(outcome.campaign)
    return outcome.campaign
  }

  function show(next: Campaign) {
    unfollow?.()
    unfollow = undefined
    lost.value = false
    updatedAt.value = new Date()
    campaign.value = next
    // What the backend stored replaces what we knew about an approval that has ended.
    if (next.approved_at || !undecided(next.campaign_id)) dismiss(next.campaign_id)
    if (!next.progress || !pending(next.progress)) return
    unfollow = api.followProgress(next.campaign_id, {
      onProgress: (progress) => (campaign.value = { ...next, state: progress.state, progress }),
      onAlive: () => {
        lost.value = false
        updatedAt.value = new Date()
      },
      onLost: () => (lost.value = true),
    })
  }

  const open = (id: string) => run('loading', (signal) => api.loadCampaign(id, signal))

  async function approve() {
    const shown = campaign.value
    if (!shown?.content || shown.state !== 'draft' || current || undecided(shown.campaign_id)) return null
    const intent = { id: shown.campaign_id, revision: shown.content.revision, version: shown.audience_version, messages: shown.preview.audience.planned_deliveries }
    return settle(intent, (signal) => api.approveCampaign(intent.id, intent.revision, intent.version, signal))
  }

  function note(intent: Intent, phase: Approval['phase']) {
    approvals.value = [...approvals.value.filter((a) => a.id !== intent.id), { ...intent, phase }]
    // Kept for a reload until the outcome is certain.
    store.write(approvals.value.filter((a) => a.phase === 'unknown' || undecided(a.id)).map(({ phase: _, ...kept }) => kept))
  }

  function dismiss(id: string) {
    if (!approvals.value.some((a) => a.id === id)) return
    approvals.value = approvals.value.filter((a) => a.id !== id)
    store.write(store.read().filter((a) => a.id !== id))
  }

  /** Sends an approval, or without `send` only looks up what became of it. */
  async function settle(intent: Intent, send?: (signal: AbortSignal) => Promise<CampaignOutcome>): Promise<Campaign | null> {
    if (campaign.value?.campaign_id === intent.id) failure.value = null
    note(intent, send ? 'approving' : 'checking') // written down before the request leaves
    const { signal } = new AbortController() // never aborted
    let outcome = await send?.(signal)
    if (!outcome || (!outcome.ok && !refusals.includes(outcome.failure.code))) {
      note(intent, 'checking')
      outcome = await check(intent, signal)
    }
    const code = outcome.ok ? '' : outcome.failure.code
    const phases: Record<string, Approval['phase']> = { '': 'approved', campaign_approved: 'already_approved', approval_unknown: 'unknown', approval_unconfirmed: 'unconfirmed' }
    note(intent, phases[code] ?? 'refused')

    // The marketer may be somewhere else by now, or may have come back in the meantime.
    const shown = campaign.value
    if (shown?.campaign_id !== intent.id) return null
    if (shown.approved_at) {
      dismiss(intent.id)
      return shown
    }
    if (!outcome.ok) {
      failure.value = outcome.failure
      return null
    }
    refreshed.value = false
    show(outcome.campaign)
    return outcome.campaign
  }

  /**
   * Asks what became of an approval without an answer. This only reads: it never approves,
   * and a draft that changed meanwhile has to be reviewed first.
   */
  async function check({ id, revision, version }: Intent, signal: AbortSignal): Promise<CampaignOutcome> {
    let failure: Failure = { code: 'approval_unknown' }
    for (const ms of CHECKS_MS) {
      await api.pause(ms)
      const outcome = await api.loadCampaign(id, signal)
      if (!outcome.ok) {
        if (outcome.failure.code === 'campaign_not_found') return outcome
        continue
      }
      const { approved_at, content, audience_version } = outcome.campaign
      if (approved_at) return outcome
      if (content?.revision !== revision) return { ok: false, failure: { code: 'content_changed' } }
      if (audience_version !== version) return { ok: false, failure: { code: 'audience_changed' } }
      failure = { code: 'approval_unconfirmed' } // it may still be on its way, so look again
    }
    return { ok: false, failure }
  }

  /** Looks up an approval again whose result could not be found out. */
  async function recheck(id: string) {
    const known = approvals.value.find((a) => a.id === id)
    if (!known || undecided(id)) return null
    const { phase: _, ...intent } = known
    return settle(intent)
  }

  /** Loads what the failed approval did not know about. It needs a new look before approving. */
  async function recover() {
    const shown = campaign.value
    if (!shown) return null
    if (failure.value?.code === 'audience_changed' && failure.value.changes) {
      return run('refreshing', (signal) => api.refreshAudience(shown.campaign_id, shown.audience_version, signal))
    }
    if (failure.value?.code === 'approval_unknown') return recheck(shown.campaign_id)
    return open(shown.campaign_id)
  }

  /** Closes the view. Approvals go on. */
  function clear() {
    current?.abort()
    current = null
    unfollow?.()
    unfollow = undefined
    campaign.value = null
    failure.value = null
    loading.value = null
    refreshed.value = false
    lost.value = false
    updatedAt.value = null
  }
  onScopeDispose(clear)

  // After a reload: the requests are gone, their results are not.
  for (const intent of store.read()) void settle(intent)

  return {
    campaign, failure, busy, refreshed: readonly(refreshed), lost: readonly(lost), updatedAt, approvals: readonly(approvals),
    open, approve, recover, recheck, dismiss, undecided, clear,
  }
}
