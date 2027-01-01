import assert from 'node:assert/strict'
import { afterEach, mock, test } from 'node:test'
import { approveCampaign, followProgress, isCampaign, loadCampaign, type Campaign, type CampaignOutcome, type Progress } from '../src/lib/campaignApi.ts'
import { describeApproval, describeReason, describeReviewFailure } from '../src/lib/failureText.ts'
import { openApprovals, type Intent } from '../src/lib/approvalStore.ts'
import { useCampaign } from '../src/lib/useCampaign.ts'

const tally = (values = {}) => ({ total: 2, pending: 2, accepted: 0, skipped: 0, failed: 0, unknown: 0, paused: false, ...values })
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

function setup(stored: Intent[] = []) {
  const store = { kept: stored, read: () => store.kept, write: (intents: Intent[]) => { store.kept = intents } }
  const calls: { name: string; args: unknown[]; answer: (outcome: CampaignOutcome) => Promise<void> }[] = []
  const followed: { progress: (p: Progress) => void; alive: () => void; lost: () => void; stopped: boolean }[] = []
  const track = (name: string) => (...args: unknown[]) =>
    new Promise<CampaignOutcome>((resolve) => {
      calls.push({ name, args: args.slice(0, -1), answer: async (outcome) => { resolve(outcome); await new Promise(setImmediate) } })
    })
  const state = useCampaign({
    loadCampaign: track('load'),
    approveCampaign: track('approve'),
    refreshAudience: track('refresh'),
    pause: async () => {},
    followProgress: (_id, { onProgress, onAlive, onLost }) => {
      const entry = { progress: onProgress, alive: onAlive, lost: onLost, stopped: false }
      followed.push(entry)
      return () => { entry.stopped = true }
    },
  }, store)
  return { calls, followed, state, store }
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
  followed[0].alive()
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

test('an approval without a clear answer is looked up, never repeated', async () => {
  const start = async () => {
    const parts = setup()
    void parts.state.open('c1')
    await parts.calls[0].answer(ok(draft))
    void parts.state.approve()
    return parts
  }
  for (const code of ['network', 'service_unavailable', 'unexpected_response', 'campaign_unavailable']) {
    const { calls, state } = await start()
    await calls[1].answer(no({ code }))
    assert.deepEqual([state.busy.value, calls[2].name, calls[2].args], ['checking', 'load', ['c1']])
    await calls[2].answer(ok(approved))
    assert.deepEqual([state.campaign.value, state.failure.value, state.busy.value], [approved, null, null])
  }

  // The answer was slow, and the campaign is approved only at the second look.
  let { calls, state } = await start()
  await calls[1].answer(no({ code: 'network' }))
  await calls[2].answer(ok(draft))
  await calls[3].answer(ok(approved))
  assert.equal(state.campaign.value, approved)

  ;({ calls, state } = await start())
  await calls[1].answer(no({ code: 'network' }))
  for (const i of [2, 3, 4]) await calls[i].answer(ok(draft))
  assert.deepEqual([state.failure.value?.code, state.campaign.value], ['approval_unconfirmed', draft])

  // Somebody saved meanwhile: this must not become what the next click approves.
  ;({ calls, state } = await start())
  await calls[1].answer(no({ code: 'network' }))
  await calls[2].answer(ok({ ...draft, content: { ...draft.content!, revision: 3 } }))
  assert.deepEqual([state.failure.value?.code, state.campaign.value?.content?.revision], ['content_changed', 2])

  ;({ calls, state } = await start())
  await calls[1].answer(no({ code: 'network' }))
  for (const i of [2, 3, 4]) await calls[i].answer(no({ code: 'network' }))
  assert.equal(state.failure.value?.code, 'approval_unknown')
  void state.recover()
  await new Promise(setImmediate)
  assert.deepEqual([calls[5].name, state.busy.value], ['load', 'checking'])
  await calls[5].answer(ok(approved))
  assert.equal(state.campaign.value, approved)
  assert.equal(calls.filter((c) => c.name === 'approve').length, 1)

  // A definite refusal needs no lookup.
  ;({ calls, state } = await start())
  await calls[1].answer(no({ code: 'audience_empty' }))
  assert.deepEqual([calls.length, state.failure.value?.code], [2, 'audience_empty'])
})

const intent: Intent = { id: 'c1', revision: 2, version: 1, messages: 4 }
const settled = () => new Promise(setImmediate)

test('leaving the page neither cancels nor hides an approval', async () => {
  const { calls, state, store } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  void state.approve()
  assert.deepEqual(store.kept, [intent]) // before the answer, in case of a reload
  state.clear()
  assert.deepEqual([state.campaign.value, state.busy.value, state.approvals.value[0].phase, state.undecided('c1')], [null, null, 'approving', 'approving'])

  // Another campaign is opened meanwhile. The answer belongs to the first one.
  const other = { ...draft, campaign_id: 'c2' }
  void state.open('c2')
  await calls[2].answer(ok(other))
  assert.equal(state.busy.value, null)
  await calls[1].answer(ok(approved))
  assert.deepEqual([state.campaign.value, state.failure.value, state.approvals.value[0].phase, store.kept], [other, null, 'approved', []])
  state.dismiss('c1')
  assert.equal(state.approvals.value.length, 0)
})

test('coming back to an undecided approval cannot send a second one', async () => {
  const { calls, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  void state.approve()
  state.clear()
  void state.open('c1')
  await calls[2].answer(ok(draft)) // not stored yet
  assert.equal(state.busy.value, 'approving')
  void state.approve()
  assert.equal(calls.length, 3)
  await calls[1].answer(no({ code: 'network' }))
  assert.equal(state.busy.value, 'checking')
  await calls[3].answer(ok(approved))
  assert.deepEqual([state.campaign.value, state.busy.value, state.approvals.value], [approved, null, []])
  assert.equal(calls.filter((c) => c.name === 'approve').length, 1)
})

test('a refusal that arrives after coming back is shown there', async () => {
  const { calls, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  void state.approve()
  state.clear()
  void state.open('c1')
  await calls[2].answer(ok(draft))
  await calls[1].answer(no({ code: 'content_changed' }))
  assert.deepEqual([state.failure.value?.code, state.busy.value], ['content_changed', null])
})

test('a late answer does not disturb a campaign already shown as approved', async () => {
  const { calls, followed, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  void state.approve()
  state.clear()
  void state.open('c1')
  await calls[2].answer(ok(approved))
  assert.deepEqual([state.approvals.value, state.busy.value], [[], null])
  await calls[1].answer(no({ code: 'network' }))
  await calls[3].answer(no({ code: 'network' }))
  await calls[4].answer(no({ code: 'network' }))
  await calls[5].answer(no({ code: 'network' }))
  assert.deepEqual([state.campaign.value, state.failure.value, state.approvals.value, followed.length, followed[0].stopped], [approved, null, [], 1, false])
})

test('a campaign approved elsewhere does not count as a refusal', async () => {
  const { calls, state } = setup()
  void state.open('c1')
  await calls[0].answer(ok(draft))
  void state.approve()
  state.clear()
  await calls[1].answer(no({ code: 'campaign_approved' }))
  assert.equal(state.approvals.value[0].phase, 'already_approved')
})

test('after a reload an approval is looked up and never repeated', async () => {
  let { calls, state, store } = setup([intent])
  await settled()
  assert.deepEqual([calls.map((c) => c.name), state.approvals.value[0].phase], [['load'], 'checking'])
  await calls[0].answer(ok(approved))
  assert.deepEqual([state.approvals.value[0].phase, store.kept], ['approved', []])

  ;({ calls, state, store } = setup([intent]))
  await settled()
  for (const i of [0, 1, 2]) await calls[i].answer(no({ code: 'network' }))
  assert.deepEqual([state.approvals.value[0].phase, store.kept], ['unknown', [intent]]) // still worth asking
  void state.recheck('c1')
  void state.recheck('c1')
  await settled()
  for (const i of [3, 4, 5]) await calls[i].answer(ok(draft))
  assert.deepEqual([state.approvals.value[0].phase, store.kept, calls.length], ['unconfirmed', [], 6])
  assert.ok(calls.every((c) => c.name === 'load'))
})

test('stored approvals are checked, and storage may be missing', () => {
  const values = new Map<string, string>()
  const storage = { getItem: (k: string) => values.get(k) ?? null, setItem: (k: string, v: string) => void values.set(k, v), removeItem: (k: string) => void values.delete(k) }
  const store = openApprovals(() => storage)
  store.write([intent])
  assert.deepEqual(store.read(), [intent])
  store.write([])
  assert.deepEqual([values.size, store.read()], [0, []])
  for (const broken of ['{', 'null', '{}', '[null, {"id":"c1"}]']) {
    values.set('approvals', broken)
    assert.deepEqual(store.read(), [])
  }
  const refused = openApprovals(() => { throw new Error('SecurityError') })
  refused.write([intent])
  assert.deepEqual(refused.read(), [])
})

/** Stands in for the browser's EventSource. */
class FakeSource extends EventTarget {
  static CLOSED = 2
  static all: FakeSource[] = []
  readyState = 1
  constructor() {
    super()
    FakeSource.all.push(this)
  }
  close() {
    this.readyState = 2
  }
  send(name: string, data?: unknown) {
    this.dispatchEvent(new MessageEvent(name, { data: JSON.stringify(data) }))
  }
}

test('notices a silent connection and keeps exactly one open', () => {
  mock.timers.enable({ apis: ['setTimeout'] })
  Object.assign(globalThis, { EventSource: FakeSource })
  FakeSource.all = []
  const seen: string[] = []
  const stop = followProgress('c1', { onProgress: (p) => seen.push(p.state), onAlive: () => seen.push('alive'), onLost: () => seen.push('lost') })
  const open = () => FakeSource.all.filter((s) => s.readyState !== 2).length
  FakeSource.all[0].send('progress', progress('sending'))
  mock.timers.tick(10_000)
  FakeSource.all[0].send('ping', {})
  mock.timers.tick(10_000)
  assert.deepEqual([seen, FakeSource.all.length], [['alive', 'sending', 'alive'], 1])
  mock.timers.tick(2_000) // 12 seconds without a sign of life
  assert.deepEqual([seen.at(-1), FakeSource.all.length, open()], ['lost', 2, 1])

  FakeSource.all[1].close() // an HTTP error
  FakeSource.all[1].dispatchEvent(new Event('error'))
  mock.timers.tick(3_000)
  assert.deepEqual([FakeSource.all.length, open()], [3, 1])
  FakeSource.all[2].send('progress', { state: 'sending' }) // not usable, so not counted as heard
  assert.equal(seen.at(-1), 'lost')
  FakeSource.all[2].send('progress', progress('completed', { pending: 0, accepted: 2 }))
  mock.timers.tick(60_000)
  assert.deepEqual([seen.at(-1), FakeSource.all.length, open()], ['completed', 3, 0])
  stop()

  const again = followProgress('c1', { onProgress: () => {}, onAlive: () => {}, onLost: () => {} })
  again()
  mock.timers.tick(60_000)
  assert.deepEqual([FakeSource.all.length, open()], [4, 0])
  mock.timers.reset()
})

test('never claims that nothing was sent when that is unknown', () => {
  for (const code of ['network', 'service_unavailable', 'unexpected_response', 'campaign_unavailable', 'approval_unconfirmed', 'approval_unknown', 'new']) {
    const { title, detail } = describeReviewFailure({ code })
    assert.doesNotMatch(title + detail, /nothing was sent/i)
  }
  for (const phase of ['approving', 'checking', 'approved', 'already_approved', 'unconfirmed', 'unknown', 'refused'] as const) {
    const { title, detail } = describeApproval({ phase, messages: 4 })
    assert.equal(/nothing was sent/i.test(title + detail), phase === 'refused')
  }
  assert.ok(describeReviewFailure({ code: 'new', message: 'pq: secret' }).detail && describeReason('new'))
})
