import assert from 'node:assert/strict'
import { test } from 'node:test'
import { effectScope, ref } from 'vue'
import type { AudiencePreview, PreviewOutcome } from '../src/lib/audienceApi.ts'
import { useAudiencePreview } from '../src/lib/useAudiencePreview.ts'

function setup(initial = 'first') {
  const brief = ref(initial)
  const calls: { brief: string; signal: AbortSignal; answer: (outcome: PreviewOutcome) => Promise<void> }[] = []
  const scope = effectScope()
  const state = scope.run(() =>
    useAudiencePreview(brief, (text, signal) =>
      new Promise((resolve) => {
        calls.push({ brief: text, signal, answer: async (outcome) => { resolve(outcome); await new Promise(setImmediate) } })
      })),
  )!
  return { brief, calls, state, scope }
}
const success = (city: string) => ({ ok: true, preview: { targeting: { city } } as AudiencePreview }) as const

test('a second click while loading sends nothing', async () => {
  const { calls, state } = setup()
  void state.analyze()
  void state.analyze()
  assert.equal(calls.length, 1)
  assert.equal(state.loading.value, true)
  await calls[0].answer(success('Ankara'))
  assert.equal(state.loading.value, false)
  assert.equal(state.preview.value?.targeting.city, 'Ankara')
})

test('blank and oversized briefs are never sent', () => {
  for (const text of ['', ' \n ', 'a'.repeat(2001)]) {
    const { calls, state } = setup(text)
    void state.analyze()
    assert.equal(calls.length, 0)
  }
})

test('a late response cannot replace a newer one', async () => {
  const { brief, calls, state } = setup()
  void state.analyze()
  brief.value = 'second'
  assert.equal(calls[0].signal.aborted, true)
  assert.equal(state.loading.value, false)
  void state.analyze()
  await calls[1].answer(success('Izmir'))
  await calls[0].answer(success('Ankara'))
  assert.equal(calls[1].brief, 'second')
  assert.equal(state.preview.value?.targeting.city, 'Izmir')
})

test('a cancelled request leaves no result or error', async () => {
  const { calls, state } = setup()
  void state.analyze()
  state.invalidate()
  await calls[0].answer({ ok: false, failure: { code: 'network' } })
  assert.equal(state.failure.value, null)
  assert.equal(state.preview.value, null)
})

test('changing the brief clears the result or error without sending anything', async () => {
  const { brief, calls, state, scope } = setup()
  void state.analyze()
  await calls[0].answer(success('Ankara'))
  brief.value = 'edited'
  assert.equal(state.preview.value, null)

  void state.analyze()
  await calls[1].answer({ ok: false, failure: { code: 'invalid_discount' } })
  brief.value = 'edited' // same text, as when a phrase is only selected
  assert.equal(state.failure.value?.code, 'invalid_discount')
  brief.value = 'edited again'
  assert.equal(state.failure.value, null)
  assert.equal(calls.length, 2)

  void state.analyze()
  scope.stop()
  assert.equal(calls[2].signal.aborted, true)
})
