import assert from 'node:assert/strict'
import { test } from 'node:test'
import { EXAMPLE_BRIEF, briefLength, briefProblem } from '../src/lib/brief.ts'

test('length counts code points', () => {
  assert.equal(briefLength('İğş'), 3)
  assert.equal(briefLength('🎉'), 1)
  assert.equal(briefLength('e\u0301'), 2)
  assert.equal(briefLength('a\nb'), 3)
})

test('limit is inclusive and emoji count once', () => {
  assert.equal(briefProblem('🎉'.repeat(2000)), null)
  assert.equal(briefProblem('a'.repeat(2001)), 'too_long')
})

test('whitespace matches Go: U+0085 is a space, U+FEFF is not', () => {
  for (const blank of ['', ' \n\t', '\u00a0\u2003', '\u0085']) assert.equal(briefProblem(blank), 'empty')
  assert.equal(briefProblem('\ufeff'), null)
  assert.equal(briefProblem(EXAMPLE_BRIEF), null)
})
