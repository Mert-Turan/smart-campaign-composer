import { onScopeDispose, readonly, ref, shallowRef } from 'vue'
import type { Failure } from './audienceApi.ts'
import { approveCampaign, followProgress, loadCampaign, pending, refreshAudience, type Campaign, type CampaignOutcome } from './campaignApi.ts'

/**
 * The stored campaign under review and its live progress. Everything shown comes from
 * the backend. An approval names exactly the revision and audience on the screen.
 */
export function useCampaign(api = { approveCampaign, followProgress, loadCampaign, refreshAudience }) {
  const campaign = shallowRef<Campaign | null>(null)
  const failure = shallowRef<Failure | null>(null)
  const busy = ref<'loading' | 'approving' | 'refreshing' | null>(null)
  const refreshed = ref(false)
  const lost = ref(false)
  let current: AbortController | null = null
  let unfollow: (() => void) | undefined

  async function run(kind: NonNullable<typeof busy.value>, request: (signal: AbortSignal) => Promise<CampaignOutcome>): Promise<Campaign | null> {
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
    campaign.value = next
    if (!next.progress || !pending(next.progress)) return
    unfollow = api.followProgress(
      next.campaign_id,
      (progress) => {
        lost.value = false
        campaign.value = { ...next, state: progress.state, progress }
      },
      () => (lost.value = true),
    )
  }

  const open = (id: string) => run('loading', (signal) => api.loadCampaign(id, signal))

  async function approve() {
    const shown = campaign.value
    if (!shown?.content || shown.state !== 'draft') return null
    return run('approving', (signal) => api.approveCampaign(shown.campaign_id, shown.content!.revision, shown.audience_version, signal))
  }

  /** Loads what the failed approval did not know about. It needs a new look before approving. */
  async function recover() {
    const shown = campaign.value
    if (!shown) return null
    if (failure.value?.code === 'audience_changed' && failure.value.changes) {
      return run('refreshing', (signal) => api.refreshAudience(shown.campaign_id, shown.audience_version, signal))
    }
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
  }
  onScopeDispose(clear)

  return { campaign, failure, busy: readonly(busy), refreshed: readonly(refreshed), lost: readonly(lost), open, approve, recover, clear }
}
