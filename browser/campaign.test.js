// The whole flow in a real browser: nginx, API, worker and mock provider run as in
// Compose. Only failures of the connection are staged, by intercepting single requests.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { after, afterEach, beforeEach, test } from 'node:test'
import { chromium } from 'playwright-core'

const site = 'http://web'
const brief =
  "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
const axe = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8')

const browser = await chromium.launch({ executablePath: '/usr/bin/chromium-browser', args: ['--no-sandbox'] })
after(() => browser.close())

let page
let posts // every request that could change something
let errors
beforeEach(async () => {
  page = await browser.newPage({ viewport: { width: 1440, height: 960 } })
  page.setDefaultTimeout(8000)
  posts = []
  errors = []
  page.on('request', (r) => r.method() === 'POST' && posts.push(r.url().split('/').pop()))
  page.on('pageerror', (e) => errors.push(e.message))
  await page.goto(site)
})
afterEach(async () => {
  assert.deepEqual(errors, [])
  await page.close()
})

const button = (name) => page.getByRole('button', { name })
const heading = (name) => page.getByRole('heading', { level: 1, name }).waitFor()
const step = async (name) => page.waitForURL(name ? new RegExp(`/campaigns/[0-9a-f-]{36}/${name}$`) : `${site}/`)
const saved = () => page.locator('.state', { hasText: /^Saved$/ }).waitFor()

async function toAudience() {
  await page.locator('#brief').fill(brief)
  await button('Analyze audience').click()
  await heading('Review your audience')
  await step('audience')
}
async function toContent() {
  await toAudience()
  await button('Continue to content').click()
  await step('content')
  await saved()
}
async function toReview() {
  await toContent()
  await button('Continue to review').click()
  await heading('Check before you send')
  await step('review')
}
const approve = () => button(/^Approve & send/).click()
const delivered = () => page.locator('.state', { hasText: /^Completed$/ }).waitFor()

async function accessible(what) {
  await page.waitForTimeout(500) // the entrance animation
  await page.evaluate(axe)
  const { violations } = await page.evaluate(() => window.axe.run())
  assert.deepEqual(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join()}`), [], what)
}

test('every step has an address, and Back and Forward change nothing', async () => {
  await toReview()
  const before = posts.length
  await page.goBack()
  await step('content')
  await saved()
  await page.goBack()
  await heading('Review your audience')
  await page.goBack()
  await step('')
  assert.equal(await page.locator('#brief').inputValue(), brief)
  for (const name of ['audience', 'content', 'review']) {
    await page.goForward()
    await step(name)
  }
  await heading('Check before you send')
  assert.equal(posts.length, before, 'going back and forward sent a POST')
})

test('every step survives a reload and is accessible', async () => {
  await accessible('brief')
  await toReview()
  const address = page.url().replace(/review$/, '')
  for (const [name, title] of [['audience', 'Review your audience'], ['content', 'Edit your messages'], ['review', 'Check before you send']]) {
    await page.goto(address + name)
    await heading(title)
    await page.reload()
    await heading(title)
    await step(name)
    await accessible(name)
  }
  await page.goto(address) // the address without a step from before
  await step('content')
  await page.goto(address + 'delivery') // not approved, and opening an address must not do it
  await step('review')
  assert.deepEqual(posts, ['preview', 'content'])
})

test('unknown addresses lead to the brief with an explanation', async () => {
  await page.goto(`${site}/campaigns/00000000-0000-0000-0000-000000000000/review`)
  await page.getByRole('alert').waitFor()
  await step('')
  await page.goto(`${site}/nonsense`)
  await heading('Start with a brief')
  await step('')
})

test('an approved campaign always opens in delivery', async () => {
  await toReview()
  const address = page.url().replace(/review$/, '')
  await approve()
  await heading('Your campaign is approved')
  await step('delivery')
  await delivered()
  await accessible('delivery')
  for (const name of ['audience', 'content', 'review', 'delivery', '']) {
    await page.goto(address + name)
    await heading('Your campaign is approved')
    await step('delivery')
  }
  assert.equal(await page.locator('textarea').count(), 0)
  await button('Start a new campaign').click()
  await step('')
  assert.equal(await page.locator('#brief').inputValue(), '')
  await page.goBack()
  await heading('Your campaign is approved')
  assert.equal(posts.filter((p) => p === 'approval').length, 1)
})

test('unsaved edits are not lost without a question', async () => {
  await toContent()
  await page.getByLabel('Subject').fill('Not saved yet')
  await page.goBack() // inside the same campaign the edits stay
  await step('audience')
  let questions = 0
  const answer = (accept) =>
    page.once('dialog', (d) => {
      questions++
      return accept ? d.accept() : d.dismiss()
    })
  answer(false)
  await page.goBack()
  await page.waitForTimeout(300)
  await step('audience')
  await page.goForward()
  await step('content')
  assert.equal(await page.getByLabel('Subject').inputValue(), 'Not saved yet')
  await page.goBack()
  await step('audience')
  answer(true)
  await page.goBack()
  await heading('Start with a brief') // the address changes before the question is answered
  await step('')
  assert.equal(questions, 2)
})

test('the editor is locked while the review opens', async () => {
  await toContent()
  let release
  const held = new Promise((resolve) => (release = resolve))
  await page.route(/\/api\/campaigns\/[0-9a-f-]{36}$/, async (route) => {
    await held
    await route.continue()
  })
  await button('Continue to review').click()
  await page.waitForFunction(() => document.querySelector('.card textarea, .card input')?.matches(':disabled, [readonly]'))
  release()
  await heading('Check before you send')
})

test('an approval without an answer is looked up, not repeated', async () => {
  await toReview()
  await page.route('**/approval', async (route) => {
    await route.fetch() // the backend approves
    await route.fulfill({ status: 502, body: 'Bad Gateway' })
  })
  await approve()
  await heading('Your campaign is approved')
  await delivered()
  assert.equal(posts.filter((p) => p === 'approval').length, 1)
})

test('an approval that never arrived can be repeated', async () => {
  await toReview()
  let blocked = true
  await page.route('**/approval', (route) => (blocked ? route.abort() : route.continue()))
  await approve()
  await page.getByRole('alert').waitFor()
  await step('review')
  await accessible('unconfirmed approval')
  blocked = false
  await approve()
  await delivered()
})

test('a lost progress stream is shown and recovers', async () => {
  await toReview()
  let down = true
  await page.route('**/events', (route) => (down ? route.abort() : route.continue()))
  await approve()
  await heading('Your campaign is approved')
  const live = page.locator('.live')
  await live.filter({ hasText: /connect/i }).waitFor()
  down = false
  await delivered()
})

test('phones show every step without sideways scrolling', async () => {
  await page.setViewportSize({ width: 360, height: 740 })
  // The page hides sideways overflow, so look for elements that are cut off.
  const cutOff = () =>
    [...document.querySelectorAll('body *')]
      .filter((e) => !e.closest('svg, .visually-hidden') && e.getBoundingClientRect().right > innerWidth + 1)
      .map((e) => e.className || e.tagName)
  const fits = async (what) => assert.deepEqual(await page.evaluate(cutOff), [], what)
  await fits('brief')
  await toAudience()
  await fits('audience')
  await button('Continue to content').click()
  await saved()
  await fits('content')
  await button('Continue to review').click()
  await heading('Check before you send')
  await fits('review')
  await approve()
  await delivered()
  await fits('delivery')
})
