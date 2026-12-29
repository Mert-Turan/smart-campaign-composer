import assert from 'node:assert/strict'
import { afterEach, mock, test } from 'node:test'
import { approveCampaign, isCampaign, loadCampaign, type Campaign, type CampaignOutcome, type Progress } from '../src/lib/campaignApi.ts'
import { describeReason, describeReviewFailure } from '../src/lib/failureText.ts'
import { useCampaign } from '../src/lib/useCampaign.ts'

const tally = (values = {}) => ({ total: 2, pending: 2, accepted: 0, skipped: 0, failed: 0, unknown: 0, ...values })
const progress = (state = 'queued', values = {}): Progress => ({ state: state as Progress['state'], sms: tally(values), email: tally(values), outcomes: [] })
const draft: Campaign = {
  campaign_id: 'c1',
  state: 'draft',
  brief: 'b',
  preview: {
    campaign_id: 'c1',
    status: 'eligible',
    targeting: { city: 'Istanbul', window_days: 30, window_start: '2026-11-28T09:00:00Z', evaluated_at: '2026-12-28T09:00:00Z', conditions: ['x'] },
    offer: { type: 'percentage_discount', percent: 30 },
    audience: { matched_customers: 3, eligible_sms: 2, eligible_email: 2, planned_deliveries: 4 },
    content_preferences: [],
  },
  audience_version: 1,
  content: {
    revision: 2,
    content: { greeting: 'Hi {{first_name}}', neutral_greeting: 'Hi', sms_body: '%30', email_subject: 's', email_body: '%30' },
    assignments: { sms: { personalized: 2, neutral_missing_name: 0, neutral_too_long: 0 }, email: { personalized: 2, neutral_missing_name: 0, neutral_too_long: 0 } },
  },
  approved_at: null,
  progress: null,
}
const approved: Campaign = { ...draft, state: 'queued', approved_at: '2026-12-29T09:00:00Z', progress: progress() }
const signal = () => new AbortController().signal

afterEach(() => mock.restoreAll())

test('accepts only campaigns whose parts agree', () => {
  assert.ok(isCampaign(draft) && isCampaign(approved) && isCampaign({ ...draft, content: null }))
  for (const wrong of [
    null,
    { ...draft, state: 'queued' },
    { ...draft, state: 'done' },
    { ...approved, state: 'draft' },
    { ...approved, content: null },
    { ...approved, approved_at: 'soon' },
    { ...approved, progress: progress('queued', { accepted: 1 }) }, // parts exceed the total
    { ...draft, preview: { ...draft.preview, status: 'no_matches' } },
  ]) assert.equal(isCampaign(wrong), false)
})

test('an approval names only what was reviewed', async () => {
  const post = mock.method(globalThis, 'fetch', async () => new Response(JSON.stringify(approved)))
  assert.deepEqual(await approveCampaign('c1', 2, 1, signal()), { ok: true, campaign: approved })
  const [url, init] = post.mock.calls[0].arguments as unknown as [string, RequestInit]
  assert.deepEqual([url, init.method, JSON.parse(init.body as string)], ['/api/campaigns/c1/approval', 'POST', { revision: 2, audience_version: 1 }])
  mock.restoreAll()

  const changes = { left_segment: 1, consent_withdrawn: 2, name_changed: 0 }
  mock.method(globalThis, 'fetch', async () => new Response(JSON.stringify({ error: { code: 'audience_changed', message: 'x', changes } }), { status: 409 }))
  const outcome = await loadCampaign('c1', signal())
  assert.ok(!outcome.ok)
  assert.deepEqual(outcome.failure.changes, changes)
  const { detail } = describeReviewFailure(outcome.failure)
  assert.match(detail, /1 customer no longer matches the rules\. 2 customers withdrew consent\. Nothing was sent/)
})

function setup() {
  const calls: { name: string; args: unknown[]; answer: (outcome: CampaignOutcome) => Promise<void> }[] = []
  const followed: { progress: (p: Progress) => void; lost: () => void; stopped: boolean }[] = []
  const track = (name: string) => (...args: unknown[]) =>
    new Promise<CampaignOutcome>((resolve) => {
      calls.push({ name, args: args.slice(0, -1), answer: async (outcome) => { resolve(outcome); await new Promise(setImmediate) } })
    })
  const state = useCampaign({
    loadCampaign: track('load'),
    approveCampaign: track('approve'),
    refreshAudience: track('refresh'),
    followProgress: (_id, progress, lost) => {
      const entry = { progress, lost, stopped: false }
      followed.push(entry)
      return () => { entry.stopped = true }
    },
  })
  return { calls, followed, state }
}
const ok = (campaign: Campaign): CampaignOutcome => ({ ok: true, campaign })
const no = (failure: object) => ({ ok: false, failure }) as CampaignOutcome

test('approves once and follows the stored results', async () => {
  const { calls, followed, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  assert.equal(followed.length, 0)
  void state.approve()
  void state.approve()
  assert.deepEqual(calls.slice(1).map((c) => [c.name, c.args]), [['approve', ['c1', 2, 1]]])
  await calls[1].answer(ok(approved))
  void state.approve() // already approved
  assert.equal(calls.length, 2)

  followed[0].lost()
  assert.equal(state.lost.value, true)
  followed[0].progress(progress('completed', { pending: 0, accepted: 2 }))
  assert.deepEqual([state.lost.value, state.campaign.value?.state, state.campaign.value?.progress?.sms.accepted], [false, 'completed', 2])
  state.clear()
  assert.equal(followed[0].stopped, true)
})

test('a finished campaign is not followed', async () => {
  const { calls, followed, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok({ ...approved, state: 'completed', progress: progress('completed', { pending: 0, accepted: 2 }) }))
  assert.equal(followed.length, 0)
})

test('a refused approval loads what changed and does not approve by itself', async () => {
  const { calls, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  void state.approve()
  await calls[1].answer(no({ code: 'audience_changed', changes: { left_segment: 1, consent_withdrawn: 0, name_changed: 0 } }))
  assert.equal(state.campaign.value, draft)
  void state.recover()
  assert.deepEqual([calls[2].name, calls[2].args], ['refresh', ['c1', 1]])
  await calls[2].answer(ok({ ...draft, audience_version: 2 }))
  assert.deepEqual([state.refreshed.value, state.failure.value, calls.length], [true, null, 3])

  void state.approve()
  assert.deepEqual(calls[3].args, ['c1', 2, 2])
  await calls[3].answer(no({ code: 'content_changed' }))
  void state.recover()
  assert.equal(calls[4].name, 'load')
  state.clear()
  await calls[4].answer(ok(draft))
  assert.equal(state.campaign.value, null) // too late
})

test('never claims that nothing was sent when that is unknown', () => {
  assert.doesNotMatch(describeReviewFailure({ code: 'network' }).detail, /Nothing was sent/)
  assert.ok(describeReviewFailure({ code: 'new', message: 'pq: secret' }).detail && describeReason('new'))
})
