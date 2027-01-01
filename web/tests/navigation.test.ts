import assert from 'node:assert/strict'
import { test } from 'node:test'
import { effectScope } from 'vue'
import { allowedStep, formatAddress, parseAddress, type Address } from '../src/lib/navigation.ts'
import { useNavigation } from '../src/lib/useNavigation.ts'

const id = '6f1c2b1e-0000-4000-8000-0123456789ab'

test('reads and writes addresses', () => {
  for (const path of ['/', `/campaigns/${id}`, `/campaigns/${id}/audience`, `/campaigns/${id}/content`, `/campaigns/${id}/review`, `/campaigns/${id}/delivery`]) {
    assert.equal(formatAddress(parseAddress(path)), path)
  }
  assert.deepEqual(parseAddress(`/campaigns/${id}/elsewhere`), { id, step: null })
  assert.deepEqual(parseAddress(`/campaigns/${id}/review/`), { id, step: 'review' })
  for (const path of ['/nothing', '/campaigns', '/campaigns/1', `/campaigns/${id}x`, `/campaigns/${id.toUpperCase()}`, `/campaigns/${id}/review/x`]) {
    assert.deepEqual(parseAddress(path), { id: null, step: null })
  }
})

test('shows only steps the stored campaign allows', () => {
  const step = (asked: Address['step'], saved: boolean, approved = false) => allowedStep(asked, { saved, approved })
  assert.deepEqual((['audience', 'content', 'review', 'delivery', null] as const).map((s) => step(s, false)), ['audience', 'content', 'audience', 'audience', 'audience'])
  assert.deepEqual((['audience', 'content', 'review', 'delivery', null] as const).map((s) => step(s, true)), ['audience', 'content', 'review', 'review', 'content'])
  for (const asked of ['audience', 'content', 'review', 'delivery', null] as const) {
    assert.equal(step(asked, true, true), 'delivery')
    // Nothing is editable while an approval waits for its answer.
    assert.equal(allowedStep(asked, { saved: true, approved: false, undecided: true }), 'review')
    assert.equal(allowedStep(asked, { saved: true, approved: true, undecided: true }), 'delivery')
  }
})

/** A browser with a real history list. Like the real one, go() reports later. */
function browser(path: string) {
  const target = new EventTarget()
  const entries: { path: string; state: { position: number } | null }[] = [{ path, state: null }]
  let at = 0
  const location = { get pathname() { return entries[at].path } }
  const move = (delta: number) => {
    at += delta
    target.dispatchEvent(Object.assign(new Event('popstate'), { state: entries[at].state }))
  }
  const history = {
    get length() { return entries.length },
    get state() { return entries[at].state },
    pushState(state: { position: number }, _: string, path: string) {
      entries.splice(++at, Infinity, { path, state })
    },
    replaceState(state: { position: number }, _: string, path: string) {
      entries[at] = { path, state }
    },
    go: move,
  }
  const window = {
    location, history,
    addEventListener: target.addEventListener.bind(target),
    removeEventListener: target.removeEventListener.bind(target),
  } as unknown as Window
  return { window, move, paths: () => entries.map((e) => e.path), path: () => location.pathname }
}

function navigate(path: string) {
  const b = browser(path)
  const arrived: string[] = []
  const guard = { leave: true }
  const scope = effectScope()
  const nav = scope.run(() => useNavigation(() => guard.leave, (to) => arrived.push(formatAddress(to)), b.window))!
  return { ...b, ...nav, arrived, guard, scope }
}

test('moving on adds an entry, corrections do not', () => {
  const n = navigate('/')
  n.go({ id, step: 'audience' })
  n.go({ id, step: 'content' })
  n.go({ id, step: 'content' }) // already there
  n.go({ id, step: 'review' })
  n.go({ id, step: 'delivery' }, true)
  assert.deepEqual(n.paths(), ['/', `/campaigns/${id}/audience`, `/campaigns/${id}/content`, `/campaigns/${id}/delivery`])
  assert.deepEqual(n.arrived, []) // the page moved itself
  n.move(-1)
  assert.deepEqual([n.arrived, n.address.value.step], [[`/campaigns/${id}/content`], 'content'])
  n.move(1)
  assert.equal(n.address.value.step, 'delivery')
  n.scope.stop()
  n.move(-1)
  assert.equal(n.arrived.length, 2) // no listener stays behind
})

test('a refused move goes back to where it was, in both directions', () => {
  const n = navigate('/')
  n.go({ id, step: 'content' })
  n.go({ id: null, step: null })
  n.move(-1)
  n.guard.leave = false
  for (const delta of [-1, 1]) {
    n.move(delta)
    assert.deepEqual([n.path(), n.address.value.step, n.arrived.length], [`/campaigns/${id}/content`, 'content', 1])
  }
  n.guard.leave = true
  n.move(-1)
  assert.deepEqual([n.path(), n.arrived.length], ['/', 2])
})
