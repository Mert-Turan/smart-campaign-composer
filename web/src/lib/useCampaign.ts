import { onScopeDispose, readonly, ref, shallowRef } from 'vue'
import type { Failure } from './audienceApi.ts'
import { approveCampaign, followProgress, loadCampaign, pending, refreshAudience, type Campaign, type CampaignOutcome } from './campaignApi.ts'

type Busy = 'loading' | 'approving' | 'checking' | 'refreshing'

// Only these answers prove that an approval changed nothing. After anything else, a
// timeout or a gateway error for example, it may have been stored.
const refusals = ['invalid_request', 'campaign_not_found', 'content_missing', 'content_changed', 'invalid_content', 'audience_changed', 'audience_empty', 'campaign_approved']

const CHECKS_MS = [0, 1000, 3000]
const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

/**
 * The stored campaign under review and its live progress. Everything shown comes from
 * the backend. An approval names exactly the revision and audience on the screen.
 */
export function useCampaign(api = { approveCampaign, followProgress, loadCampaign, refreshAudience, pause }) {
  const campaign = shallowRef<Campaign | null>(null)
  const failure = shallowRef<Failure | null>(null)
  const busy = ref<Busy | null>(null)
  const refreshed = ref(false)
  const lost = ref(false)
  /** When the server last confirmed the counts. */
  const updatedAt = shallowRef<Date | null>(null)
  let current: AbortController | null = null
  let unfollow: (() => void) | undefined

  async function run(kind: Busy, request: (signal: AbortSignal) => Promise<CampaignOutcome>): Promise<Campaign | null> {
    if (current) return null
    const controller = new AbortController()
    current = controller
    busy.value = kind
    failure.value = null
    const outcome = await request(controller.signal)
    if (current !== controller) return null
    current = null
    busy.value = null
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
    if (!shown?.content || shown.state !== 'draft') return null
    return run('approving', async (signal) => {
      const outcome = await api.approveCampaign(shown.campaign_id, shown.content!.revision, shown.audience_version, signal)
      if (outcome.ok || refusals.includes(outcome.failure.code) || signal.aborted) return outcome
      busy.value = 'checking'
      return check(shown, signal)
    })
  }

  /**
   * Asks what became of an approval without an answer. This only reads: it never approves,
   * and a draft that changed meanwhile has to be reviewed first.
   */
  async function check(shown: Campaign, signal: AbortSignal): Promise<CampaignOutcome> {
    let failure: Failure = { code: 'approval_unknown' }
    for (const ms of CHECKS_MS) {
      await api.pause(ms)
      if (signal.aborted) break
      const outcome = await api.loadCampaign(shown.campaign_id, signal)
      if (!outcome.ok) {
        if (outcome.failure.code === 'campaign_not_found') return outcome
        continue
      }
      const { approved_at, content, audience_version } = outcome.campaign
      if (approved_at) return outcome
      if (content?.revision !== shown.content?.revision) return { ok: false, failure: { code: 'content_changed' } }
      if (audience_version !== shown.audience_version) return { ok: false, failure: { code: 'audience_changed' } }
      failure = { code: 'approval_unconfirmed' } // it may still be on its way, so look again
    }
    return { ok: false, failure }
  }

  /** Loads what the failed approval did not know about. It needs a new look before approving. */
  async function recover() {
    const shown = campaign.value
    if (!shown) return null
    if (failure.value?.code === 'audience_changed' && failure.value.changes) {
      return run('refreshing', (signal) => api.refreshAudience(shown.campaign_id, shown.audience_version, signal))
    }
    if (failure.value?.code === 'approval_unknown') return run('checking', (signal) => check(shown, signal))
    return open(shown.campaign_id)
  }

  function clear() {
    current?.abort()
    current = null
    unfollow?.()
    unfollow = undefined
    campaign.value = null
    failure.value = null
    busy.value = null
    refreshed.value = false
    lost.value = false
    updatedAt.value = null
  }
  onScopeDispose(clear)

  return { campaign, failure, busy: readonly(busy), refreshed: readonly(refreshed), lost: readonly(lost), updatedAt, open, approve, recover, clear }
}
