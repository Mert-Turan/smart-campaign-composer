import assert from 'node:assert/strict'
import { afterEach, mock, test } from 'node:test'
import { ref } from 'vue'
import { generateContent, saveContent, type Content, type OnDelta, type RevisionOutcome } from '../src/lib/contentApi.ts'
import { describeContentFailure } from '../src/lib/failureText.ts'
import { neutralSmsLength, render } from '../src/lib/render.ts'
import { useContentDraft } from '../src/lib/useContentDraft.ts'

const content: Content = {
  greeting: 'Selam {{first_name}},', neutral_greeting: 'Selam,', sms_body: '%30 indirim 🎉',
  email_subject: 'Sepetin hazır', email_body: 'İlk satır\n\n%30 indirim',
}
const tally = { personalized: 2, neutral_missing_name: 1, neutral_too_long: 0 }
const revision = (n: number, changes: Partial<Content> = {}) => ({
  revision: n, content: { ...content, ...changes }, assignments: { sms: tally, email: tally },
})
const event = (name: string, data: unknown) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`
const signal = () => new AbortController().signal

afterEach(() => mock.restoreAll())

/** Serves the text as a stream cut every `size` bytes. */
function respond(text: string, size = 7, broken = false) {
  const bytes = new TextEncoder().encode(text)
  const body = new ReadableStream({
    start(controller) {
      for (let i = 0; i < bytes.length; i += size) controller.enqueue(bytes.slice(i, i + size))
      if (broken) controller.error(new Error('reset'))
      else controller.close()
    },
  })
  return mock.method(globalThis, 'fetch', async () => new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }))
}

test('reads events wherever the network cuts them', async () => {
  const text = event('delta', { field: 'sms_body', text: '%30 ğ' }) + event('delta', { field: 'sms_body', text: '\n\n🎉' }) + event('complete', revision(1))
  for (let size = 1; size < 40; size++) {
    respond(text, size)
    let sms = ''
    const outcome = await generateContent('c1', (field, more) => { if (field === 'sms_body') sms += more }, signal())
    assert.equal(sms, '%30 ğ\n\n🎉')
    assert.deepEqual(outcome, { ok: true, revision: revision(1) })
    mock.restoreAll()
  }
})

test('a stream without a final event is a failure', async () => {
  const delta = event('delta', { field: 'greeting', text: 'Se' })
  const code = async (text: string, broken = false) => {
    respond(text, 7, broken)
    const outcome = await generateContent('c1', () => {}, signal())
    mock.restoreAll()
    return outcome.ok ? 'ok' : outcome.failure.code
  }
  assert.equal(await code(delta), 'interrupted')
  assert.equal(await code(delta, true), 'interrupted')
  assert.equal(await code(event('complete', revision(1)).trimEnd()), 'interrupted')
  assert.equal(await code(delta + event('error', { code: 'model_unavailable', message: 'x' })), 'model_unavailable')
  assert.equal(await code(event('complete', { ...revision(1), content: { greeting: 'x' } })), 'unexpected_response')
  assert.equal(await code(event('delta', { field: 'approved', text: 'yes' })), 'unexpected_response')
})

test('errors before the stream and from saving keep their details', async () => {
  const reply = (status: number, body: string) => mock.method(globalThis, 'fetch', async () => new Response(body, { status }))
  reply(502, '<html>')
  assert.deepEqual(await generateContent('c1', () => {}, signal()), { ok: false, failure: { code: 'service_unavailable' } })
  mock.restoreAll()
  const problems = [{ field: 'sms_body', message: 'Too long.' }]
  const post = reply(422, JSON.stringify({ error: { code: 'invalid_content', message: 'x', problems } }))
  const outcome = await saveContent('c1', 3, content, signal())
  assert.ok(!outcome.ok && outcome.failure.code === 'invalid_content')
  assert.deepEqual(outcome.failure.problems, problems)
  assert.deepEqual(JSON.parse((post.mock.calls[0].arguments as unknown as [string, RequestInit])[1].body as string), { base_revision: 3, content })
})

test('renders like the backend', () => {
  assert.deepEqual(render(content, ' Zeynep '), {
    sms: 'Selam Zeynep, %30 indirim 🎉', smsLength: 27, smsTooLongWithName: false, emailBody: 'Selam Zeynep,\n\nİlk satır\n\n%30 indirim',
  })
  assert.equal(render(content, ' ').sms, 'Selam, %30 indirim 🎉')
  assert.equal(render(content, '$& {{first_name}}').sms, 'Selam $& {{first_name}}, %30 indirim 🎉')
  // "Selam ," and a space leave 160 - 8 - 13 = 139 code points for the name.
  assert.equal(render(content, 'ğ'.repeat(139)).smsLength, 160)
  const long = render(content, 'ğ'.repeat(140))
  assert.deepEqual([long.smsTooLongWithName, long.sms, long.emailBody.includes('ğ')], [true, 'Selam, %30 indirim 🎉', true])
  assert.equal(neutralSmsLength(content), 20)
})

function setup() {
  const id = ref<string | undefined>('c1')
  type Call = { args: unknown[]; signal: AbortSignal; delta: OnDelta; answer: (outcome: RevisionOutcome) => Promise<void> }
  const generations: Call[] = []
  const saves: Call[] = []
  const track = (list: Call[], args: unknown[], signal: AbortSignal, delta: OnDelta = () => {}) =>
    new Promise<RevisionOutcome>((resolve) => {
      list.push({ args, signal, delta, answer: async (outcome) => { resolve(outcome); await new Promise(setImmediate) } })
    })
  const state = useContentDraft(id, {
    generateContent: (campaign, delta, signal) => track(generations, [campaign], signal, delta),
    saveContent: (campaign, base, text, signal) => track(saves, [campaign, base, text], signal),
  })
  return { id, generations, saves, state }
}
const done = (n: number, changes?: Partial<Content>) => ({ ok: true, revision: revision(n, changes) }) as const
const failed = (failure: object) => ({ ok: false, failure }) as RevisionOutcome

test('streamed text is provisional and one generation runs at a time', async () => {
  const { generations, state } = setup()
  void state.generate()
  void state.generate()
  assert.equal(generations.length, 1)
  generations[0].delta('sms_body', '%30 ')
  generations[0].delta('sms_body', 'ind')
  assert.equal(state.content.value.sms_body, '%30 ind')
  assert.equal(state.writing.value, 'sms_body')
  state.edit('sms_body', 'typed')
  await generations[0].answer(done(1))
  assert.deepEqual(state.content.value, content)
  assert.equal(state.dirty.value, false)
})

test('cancelled and failed generations keep the marketer’s draft', async () => {
  const { generations, state } = setup()
  void state.generate()
  await generations[0].answer(done(1))
  state.edit('email_subject', 'Benim konum')
  assert.equal(state.edited.value, true)

  void state.generate()
  generations[1].delta('email_subject', 'Yeni')
  state.cancel()
  assert.equal(generations[1].signal.aborted, true)
  generations[1].delta('email_subject', ' geç')
  await generations[1].answer(done(2, { email_subject: 'Yeni geç' }))
  assert.equal(state.content.value.email_subject, 'Benim konum')

  void state.generate()
  await generations[2].answer(failed({ code: 'interrupted' }))
  assert.equal(state.content.value.email_subject, 'Benim konum')
  assert.equal(state.failure.value?.code, 'interrupted')
})

test('another campaign discards drafts and late answers', async () => {
  const { id, generations, state } = setup()
  void state.generate()
  id.value = 'c2'
  assert.equal(generations[0].signal.aborted, true)
  await generations[0].answer(done(1))
  assert.equal(state.saved.value, null)
  void state.generate()
  await generations[1].answer(done(1))
  assert.deepEqual(generations[1].args, ['c2'])
  id.value = undefined
  assert.equal(state.content.value.sms_body, '')
  void state.generate()
  assert.equal(generations.length, 2)
})

test('saving validates, keeps later typing and survives a conflict', async () => {
  const { generations, saves, state } = setup()
  void state.generate()
  await generations[0].answer(done(1))
  void state.save()
  assert.equal(saves.length, 0) // nothing changed

  state.edit('sms_body', '%50')
  void state.save()
  void state.save()
  void state.generate() // not while saving
  assert.deepEqual([saves.length, generations.length], [1, 1])
  await saves[0].answer(failed({ code: 'invalid_content', problems: [{ field: 'sms_body', message: 'Wrong.' }] }))
  assert.equal(state.problems.value.length, 1)
  state.edit('sms_body', '%30 a')
  assert.deepEqual([state.problems.value.length, state.failure.value], [0, null])

  void state.save()
  state.edit('sms_body', '%30 ab')
  await saves[1].answer(done(2, { sms_body: '%30 a' }))
  assert.deepEqual([state.content.value.sms_body, state.dirty.value], ['%30 ab', true])

  void state.save()
  await saves[2].answer(failed({ code: 'content_changed', revision: 7 }))
  assert.equal(state.content.value.sms_body, '%30 ab')
  void state.save()
  assert.equal(saves[3].args[1], 7)
  await saves[3].answer(done(8, { sms_body: '%30 ab' }))
  assert.deepEqual([state.dirty.value, state.edited.value], [false, true])
})

test('every content failure has a title and a next step', () => {
  for (const code of ['invalid_content', 'content_changed', 'content_unavailable', 'service_unavailable', 'something_new']) {
    const { title, detail } = describeContentFailure({ code, message: 'pq: secret' })
    assert.ok(title && detail && !(title + detail).includes('pq'))
  }
})
