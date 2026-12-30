// Client for POST /api/audience/preview. The contract is defined in backend/internal/segment.

const statuses = ['eligible', 'no_matches', 'no_consent'] as const

export interface AudiencePreview {
  /** Present only when eligible. Content generation refers to it. */
  campaign_id?: string
  status: (typeof statuses)[number]
  targeting: {
    city: string
    window_days: number
    window_start: string
    evaluated_at: string
    conditions: string[]
  }
  offer: { type: 'percentage_discount'; percent: number }
  audience: {
    matched_customers: number
    eligible_sms: number
    eligible_email: number
    planned_deliveries: number
  }
  content_preferences: string[]
}

/** The first three are ours. Every other code comes from the backend. */
export type FailureCode = 'network' | 'service_unavailable' | 'unexpected_response' | (string & {})

export interface Failure {
  code: FailureCode
  message?: string
  criterion?: string
  phrase?: string
  problems?: Problem[]
  /** Reviewed customers who changed, sent with audience_changed. */
  changes?: AudienceChanges
}

export interface AudienceChanges {
  left_segment: number
  consent_withdrawn: number
  name_changed: number
}

/** A field of the drafts that did not pass backend validation. */
export interface Problem {
  field: string
  message: string
}

export type PreviewOutcome = { ok: true; preview: AudiencePreview } | { ok: false; failure: Failure }

// The backend gives up after 15 seconds.
const TIMEOUT_MS = 35_000 // the backend gives up after 30 seconds

/** Never throws. An aborted request resolves to a failure, which the caller ignores. */
export async function previewAudience(brief: string, signal: AbortSignal): Promise<PreviewOutcome> {
  let status: number
  let text: string
  try {
    const response = await fetch('/api/audience/preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ brief }),
      signal: AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS)]),
    })
    status = response.status
    text = await response.text()
  } catch {
    return { ok: false, failure: { code: 'network' } }
  }
  return readResponse(status, text)
}

export function readResponse(status: number, text: string): PreviewOutcome {
  let body: unknown
  try {
    body = JSON.parse(text)
  } catch {
    body = undefined // such as an nginx error page
  }
  if (status === 200 && isPreview(body)) return { ok: true, preview: body }
  return { ok: false, failure: readFailure(status, body) }
}

/** Reads the error envelope every backend endpoint shares. */
export function readFailure(status: number, body: unknown): Failure {
  const error = isRecord(body) && isRecord(body.error) ? body.error : undefined
  if (status >= 400 && error && typeof error.code === 'string') {
    const failure: Failure = {
      code: error.code,
      message: optionalText(error.message),
      criterion: optionalText(error.criterion),
      phrase: optionalText(error.phrase),
    }
    if (Array.isArray(error.problems)) failure.problems = error.problems.filter(isProblem)
    if (isChanges(error.changes)) failure.changes = error.changes
    return failure
  }
  return { code: status >= 502 && status <= 504 ? 'service_unavailable' : 'unexpected_response' }
}

export function isPreview(body: unknown): body is AudiencePreview {
  if (!isRecord(body)) return false
  const { campaign_id, status, targeting, offer, audience, content_preferences } = body
  return (
    statuses.some((known) => known === status) &&
    isRecord(targeting) &&
    typeof targeting.city === 'string' &&
    typeof targeting.window_days === 'number' &&
    isDate(targeting.window_start) &&
    isDate(targeting.evaluated_at) &&
    isTextList(targeting.conditions) &&
    targeting.conditions.length > 0 &&
    isRecord(offer) &&
    offer.type === 'percentage_discount' &&
    isPercent(offer.percent) &&
    isRecord(audience) &&
    status === statusOf(audience) &&
    (status === 'eligible') === (typeof campaign_id === 'string' && campaign_id !== '') &&
    isTextList(content_preferences)
  )
}

/**
 * The status these counts imply, or undefined when they contradict each other. This only
 * checks that the numbers we display agree. Who qualifies is decided by the backend.
 */
function statusOf(audience: Record<string, unknown>): AudiencePreview['status'] | undefined {
  const { matched_customers: matched, eligible_sms: sms, eligible_email: email, planned_deliveries: planned } = audience
  if (!isCount(matched) || !isCount(sms) || !isCount(email)) return undefined
  if (sms > matched || email > matched || planned !== sms + email) return undefined
  if (matched === 0) return 'no_matches'
  return planned === 0 ? 'no_consent' : 'eligible'
}

/** Above 0, at most 100, two decimals. Rounding to hundredths returns the same double for any such value. */
const isPercent = (value: unknown) =>
  typeof value === 'number' && value > 0 && value <= 100 && Math.round(value * 100) / 100 === value

export const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null
export const isCount = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) >= 0
const isProblem = (value: unknown): value is Problem =>
  isRecord(value) && typeof value.field === 'string' && typeof value.message === 'string'
const isChanges = (value: unknown): value is AudienceChanges =>
  isRecord(value) && [value.left_segment, value.consent_withdrawn, value.name_changed].every(isCount)
export const isDate = (value: unknown) => typeof value === 'string' && !Number.isNaN(Date.parse(value))
const isTextList = (value: unknown) => Array.isArray(value) && value.every((item) => typeof item === 'string')
const optionalText = (value: unknown) => (typeof value === 'string' && value !== '' ? value : undefined)
