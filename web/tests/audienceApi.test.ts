import assert from 'node:assert/strict'
import { afterEach, mock, test } from 'node:test'
import { previewAudience, readResponse } from '../src/lib/audienceApi.ts'
import { describeFailure } from '../src/lib/failureText.ts'

const preview = {
  campaign_id: 'c1',
  status: 'eligible',
  targeting: {
    city: 'Bursa', window_days: 9, window_start: '2026-12-20T09:00:00Z', evaluated_at: '2026-12-29T09:00:00.123456Z',
    conditions: ['City is Bursa.'],
  },
  offer: { type: 'percentage_discount', percent: 7.99 },
  audience: { matched_customers: 5, eligible_sms: 4, eligible_email: 3, planned_deliveries: 7 },
  content_preferences: [],
}
const failureOf = (status: number, body: unknown) => {
  const outcome = readResponse(status, typeof body === 'string' ? body : JSON.stringify(body))
  assert.equal(outcome.ok, false)
  return outcome.failure
}

afterEach(() => mock.restoreAll())

const withAudience = (status: string, matched: number, sms: number, email: number, planned = sms + email) => ({
  ...preview,
  campaign_id: status === 'eligible' ? 'c1' : undefined,
  status,
  audience: { matched_customers: matched, eligible_sms: sms, eligible_email: email, planned_deliveries: planned },
})
const withPercent = (percent: number) => ({ ...preview, offer: { type: 'percentage_discount', percent } })

test('accepts every documented status unchanged', () => {
  for (const body of [
    preview,
    withAudience('eligible', 1, 1, 0),
    withAudience('no_matches', 0, 0, 0),
    withAudience('no_consent', 3, 0, 0),
  ]) assert.deepEqual(readResponse(200, JSON.stringify(body)), { ok: true, preview: JSON.parse(JSON.stringify(body)) })
})

test('refuses counts that contradict each other or the status', () => {
  for (const body of [
    withAudience('no_matches', 3, 0, 0),
    withAudience('no_matches', 3, 2, 2),
    withAudience('no_consent', 3, 2, 2),
    withAudience('no_consent', 0, 0, 0),
    withAudience('eligible', 0, 0, 0),
    withAudience('eligible', 3, 0, 0),
    withAudience('eligible', 5, 4, 3, 99),
    withAudience('eligible', 3, 4, 1),
    withAudience('eligible', 3, 1, 4),
  ]) assert.equal(failureOf(200, body).code, 'unexpected_response', JSON.stringify(body))
})

test('accepts every discount the backend can send and no other', () => {
  for (let points = 1; points <= 10_000; points++) {
    const percent = Number(`${Math.floor(points / 100)}.${String(points % 100).padStart(2, '0')}`)
    assert.equal(readResponse(200, JSON.stringify(withPercent(percent))).ok, true, String(percent))
  }
  for (const percent of [0, -10, 100.01, 120, 12.345, 0.001]) {
    assert.equal(failureOf(200, withPercent(percent)).code, 'unexpected_response', String(percent))
  }
})

test('refuses incomplete or unknown success bodies', () => {
  for (const body of [
    '<html>', 'null', '[]', {},
    { ...preview, status: 'done' },
    { ...preview, campaign_id: undefined },
    { ...withAudience('no_consent', 3, 0, 0), campaign_id: 'c1' },
    { ...preview, content_preferences: null },
    { ...preview, audience: { ...preview.audience, eligible_sms: -1 } },
    { ...preview, offer: { type: 'percentage_discount', percent: '30' } },
    { ...preview, targeting: { ...preview.targeting, evaluated_at: 'soon' } },
    { ...preview, targeting: { ...preview.targeting, conditions: [] } },
  ]) assert.equal(failureOf(200, body).code, 'unexpected_response')
})

test('keeps structured backend errors', () => {
  const error = { code: 'unsupported_criteria', message: 'Use both.', criterion: 'channel', phrase: 'SMS' }
  assert.deepEqual(failureOf(422, { error }), error)
  assert.equal(failureOf(502, { error: { code: 'model_unavailable', message: 'x' } }).code, 'model_unavailable')
})

test('separates a proxy error page from other unreadable errors', () => {
  assert.equal(failureOf(502, '<html>502 Bad Gateway</html>').code, 'service_unavailable')
  assert.equal(failureOf(500, 'oops').code, 'unexpected_response')
  assert.equal(failureOf(404, {}).code, 'unexpected_response')
})

test('sends the brief exactly and reports a network failure', async () => {
  const fetch = mock.method(globalThis, 'fetch', async () => new Response(JSON.stringify(preview)))
  const brief = '  İki satır\n"tırnak" 🎉 '
  assert.equal((await previewAudience(brief, new AbortController().signal)).ok, true)
  const [url, init] = fetch.mock.calls[0].arguments as [string, RequestInit]
  assert.equal(url, '/api/audience/preview')
  assert.deepEqual(JSON.parse(init.body as string), { brief })

  fetch.mock.mockImplementation(async () => { throw new TypeError('failed') })
  assert.deepEqual(await previewAudience(brief, new AbortController().signal), { ok: false, failure: { code: 'network' } })
})

test('shows backend explanations only for errors the marketer can fix', () => {
  const message = 'From the backend.'
  for (const code of ['ambiguous_targeting', 'unsupported_criteria', 'invalid_discount']) {
    assert.equal(describeFailure({ code, message }).detail, message)
    assert.notEqual(describeFailure({ code }).detail, '')
  }
  for (const code of ['invalid_request', 'model_unavailable', 'model_busy', 'model_misconfigured', 'model_declined', 'invalid_model_output', 'audience_unavailable', 'internal_error', 'something_new']) {
    const { title, detail } = describeFailure({ code, message: 'pq: relation "customers" does not exist' })
    assert.ok(title && detail)
    assert.doesNotMatch(title + detail, /pq:/)
  }
})
