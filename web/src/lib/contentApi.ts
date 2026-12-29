// Client for POST /api/campaigns/{id}/content and /revisions. The contract is
// defined in backend/internal/content.
import { isCount, isRecord, readFailure, type Failure } from './audienceApi.ts'

export const contentFields = ['greeting', 'neutral_greeting', 'sms_body', 'email_subject', 'email_body'] as const
export type ContentField = (typeof contentFields)[number]
export type Content = Record<ContentField, string>

/** How many reviewed recipients of one channel would get each version. */
export interface Tally {
  personalized: number
  neutral_missing_name: number
  neutral_too_long: number
}

/** Content the backend validated and stored. */
export interface Revision {
  revision: number
  content: Content
  assignments: { sms: Tally; email: Tally }
}

export type RevisionOutcome = { ok: true; revision: Revision } | { ok: false; failure: Failure }
export type OnDelta = (field: ContentField, text: string) => void

// The backend gives up after 45 seconds.
const GENERATION_TIMEOUT_MS = 60_000
const SAVE_TIMEOUT_MS = 20_000

/**
 * Streams a draft. This uses fetch because EventSource cannot POST and reconnects by
 * itself, which would start another generation. Never throws.
 */
export async function generateContent(campaignId: string, onDelta: OnDelta, signal: AbortSignal): Promise<RevisionOutcome> {
  let started = false
  try {
    const response = await fetch(`/api/campaigns/${encodeURIComponent(campaignId)}/content`, {
      method: 'POST',
      signal: AbortSignal.any([signal, AbortSignal.timeout(GENERATION_TIMEOUT_MS)]),
    })
    if (!response.ok || !response.body || !response.headers.get('Content-Type')?.startsWith('text/event-stream')) {
      return { ok: false, failure: readFailure(response.status, parse(await response.text())) }
    }
    started = true
    for await (const { event, data } of readEvents(response.body)) {
      const body = parse(data)
      if (event === 'delta' && isRecord(body) && isField(body.field) && typeof body.text === 'string') {
        onDelta(body.field, body.text)
      } else if (event === 'complete' && isRevision(body)) {
        return { ok: true, revision: body }
      } else if (event === 'error') {
        return { ok: false, failure: readFailure(500, { error: body }) }
      } else {
        return { ok: false, failure: { code: 'unexpected_response' } }
      }
    }
  } catch {
    // Unreachable, aborted, timed out or cut off.
  }
  return { ok: false, failure: { code: started ? 'interrupted' : 'network' } }
}

/** Sends edited text for validation. `base` is the revision it was edited from. Never throws. */
export async function saveContent(campaignId: string, base: number, content: Content, signal: AbortSignal): Promise<RevisionOutcome> {
  try {
    const response = await fetch(`/api/campaigns/${encodeURIComponent(campaignId)}/revisions`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ base_revision: base, content }),
      signal: AbortSignal.any([signal, AbortSignal.timeout(SAVE_TIMEOUT_MS)]),
    })
    const body = parse(await response.text())
    if (response.status === 200 && isRevision(body)) return { ok: true, revision: body }
    return { ok: false, failure: readFailure(response.status, body) }
  } catch {
    return { ok: false, failure: { code: 'network' } }
  }
}

/** Splits an event stream at blank lines, wherever the network cut the chunks. */
export async function* readEvents(body: ReadableStream<Uint8Array>): AsyncGenerator<{ event: string; data: string }> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return // an event without its blank line is incomplete
      buffer += decoder.decode(value, { stream: true })
      for (let end = buffer.indexOf('\n\n'); end >= 0; end = buffer.indexOf('\n\n')) {
        let event = ''
        let data = ''
        for (const line of buffer.slice(0, end).split('\n')) {
          if (line.startsWith('event: ')) event = line.slice(7)
          if (line.startsWith('data: ')) data = line.slice(6)
        }
        buffer = buffer.slice(end + 2)
        yield { event, data }
      }
    }
  } finally {
    void reader.cancel().catch(() => {})
  }
}

export function parse(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return undefined // such as an nginx error page
  }
}

const isField = (value: unknown): value is ContentField => contentFields.some((field) => field === value)
const isTally = (value: unknown) =>
  isRecord(value) && [value.personalized, value.neutral_missing_name, value.neutral_too_long].every(isCount)

export function isRevision(body: unknown): body is Revision {
  if (!isRecord(body)) return false
  const { revision, content, assignments } = body
  return (
    isCount(revision) &&
    revision > 0 &&
    isRecord(content) &&
    contentFields.every((field) => typeof content[field] === 'string') &&
    isRecord(assignments) &&
    isTally(assignments.sms) &&
    isTally(assignments.email)
  )
}
