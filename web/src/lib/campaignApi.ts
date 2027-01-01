// Client for /api/campaigns/{id}. The contract is defined in backend/internal/campaign.
import { isCount, isDate, isPreview, isRecord, readFailure, type AudiencePreview, type Failure } from './audienceApi.ts'
import { isRevision, parse, type Revision } from './contentApi.ts'

const states = ['draft', 'queued', 'sending', 'completed', 'completed_with_failures'] as const
export type CampaignState = (typeof states)[number]

export interface Tally {
  total: number
  pending: number
  accepted: number
  skipped: number
  failed: number
  unknown: number
  /** The provider asked for a break or does not answer, so nothing is sent right now. */
  paused: boolean
}

/** Counts of stored delivery results. */
export interface Progress {
  state: CampaignState
  sms: Tally
  email: Tally
  outcomes: { status: string; reason: string; count: number }[]
}

/** A stored campaign: what an approval covers, and its deliveries afterwards. */
export interface Campaign {
  campaign_id: string
  state: CampaignState
  brief: string
  preview: AudiencePreview
  audience_version: number
  content: Revision | null
  approved_at: string | null
  progress: Progress | null
}

export type CampaignOutcome = { ok: true; campaign: Campaign } | { ok: false; failure: Failure }

const TIMEOUT_MS = 20_000
const path = (id: string) => `/api/campaigns/${encodeURIComponent(id)}`

export const loadCampaign = (id: string, signal: AbortSignal) => request(path(id), undefined, signal)

/** Evaluates the stored targeting again. The result needs a new review. */
export const refreshAudience = (id: string, version: number, signal: AbortSignal) =>
  request(`${path(id)}/audience`, { audience_version: version }, signal)

/** Names what was reviewed and nothing else. The backend decides, and repeating it is safe. */
export const approveCampaign = (id: string, revision: number, version: number, signal: AbortSignal) =>
  request(`${path(id)}/approval`, { revision, audience_version: version }, signal)

/** Never throws. */
async function request(url: string, body: unknown, signal: AbortSignal): Promise<CampaignOutcome> {
  try {
    const response = await fetch(url, {
      method: body ? 'POST' : 'GET',
      headers: body ? { 'Content-Type': 'application/json' } : {},
      body: body ? JSON.stringify(body) : undefined,
      keepalive: !!body, // closing the page does not cancel what the marketer decided
      signal: AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS)]),
    })
    const answer = parse(await response.text())
    if (response.status === 200 && isCampaign(answer)) return { ok: true, campaign: answer }
    return { ok: false, failure: readFailure(response.status, answer) }
  } catch {
    return { ok: false, failure: { code: 'network' } }
  }
}

interface Follower {
  onProgress: (progress: Progress) => void
  /** The server was heard, so what is shown is current. */
  onAlive: () => void
  onLost: () => void
}

/**
 * Follows the stored results until every delivery has one. EventSource suits this GET:
 * it reconnects by itself, and every event is complete. It gives up after an HTTP error
 * and does not notice a connection that only looks open, so both cases connect again
 * here. The server sends at least a ping every 5 seconds. Returns a function that stops it.
 */
export function followProgress(id: string, { onProgress, onAlive, onLost }: Follower, retryMs = 3000, silenceMs = 12_000): () => void {
  let source: EventSource | undefined
  let retry: ReturnType<typeof setTimeout> | undefined
  let silence: ReturnType<typeof setTimeout> | undefined

  function connect() {
    stop()
    const mine = new EventSource(`${path(id)}/events`)
    source = mine
    const listen = () => {
      clearTimeout(silence)
      silence = setTimeout(() => {
        onLost()
        connect()
      }, silenceMs)
    }
    listen()
    const heard = () => {
      listen()
      onAlive()
    }
    mine.addEventListener('ping', heard)
    mine.addEventListener('progress', (event) => {
      const progress = parse((event as MessageEvent<string>).data)
      if (!isProgress(progress)) return
      heard()
      if (!pending(progress)) finish() // the server closes too, and must not be asked again
      onProgress(progress)
    })
    mine.addEventListener('error', () => {
      onLost()
      if (mine.readyState !== EventSource.CLOSED) return
      clearTimeout(silence)
      retry = setTimeout(connect, retryMs)
    })
  }
  function stop() {
    clearTimeout(retry)
    clearTimeout(silence)
    source?.close()
  }
  function finish() {
    stop()
    globalThis.removeEventListener?.('online', connect)
    globalThis.removeEventListener?.('offline', onLost)
  }
  globalThis.addEventListener?.('online', connect)
  globalThis.addEventListener?.('offline', onLost)
  connect()
  return finish
}

export const pending = (progress: Progress) => progress.sms.pending + progress.email.pending

const isState = (value: unknown): value is CampaignState => states.some((state) => state === value)

function isTally(value: unknown): value is Tally {
  if (!isRecord(value)) return false
  const parts = [value.pending, value.accepted, value.skipped, value.failed, value.unknown]
  return typeof value.paused === 'boolean' && isCount(value.total) && parts.every(isCount) && value.total === (parts as number[]).reduce((sum, n) => sum + n, 0)
}

export function isProgress(value: unknown): value is Progress {
  return (
    isRecord(value) &&
    isState(value.state) &&
    isTally(value.sms) &&
    isTally(value.email) &&
    Array.isArray(value.outcomes) &&
    value.outcomes.every((o) => isRecord(o) && typeof o.status === 'string' && typeof o.reason === 'string' && isCount(o.count))
  )
}

export function isCampaign(value: unknown): value is Campaign {
  if (!isRecord(value)) return false
  const { campaign_id, state, brief, preview, audience_version, content, approved_at, progress } = value
  const draft = state === 'draft'
  return (
    typeof campaign_id === 'string' &&
    isState(state) &&
    typeof brief === 'string' &&
    isPreview(preview) &&
    isCount(audience_version) &&
    (content === null || isRevision(content)) &&
    (draft ? approved_at === null && progress === null : content !== null && isDate(approved_at) && isProgress(progress))
  )
}
