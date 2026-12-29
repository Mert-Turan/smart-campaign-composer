export const MAX_BRIEF_LENGTH = 2000

export const EXAMPLE_BRIEF =
  "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

/** Counts Unicode code points, like the backend. String.length would count an emoji twice. */
export function briefLength(brief: string): number {
  return [...brief].length
}

export type BriefProblem = 'empty' | 'too_long'

export function briefProblem(brief: string): BriefProblem | null {
  // The same definition of whitespace as Go's strings.TrimSpace. String.trim differs slightly.
  if (!/\P{White_Space}/u.test(brief)) return 'empty'
  return briefLength(brief) > MAX_BRIEF_LENGTH ? 'too_long' : null
}
