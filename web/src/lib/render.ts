import { briefLength as length } from './brief.ts'
import type { Content } from './contentApi.ts'

// Mirrors internal/content for the live preview. Both sides run the cases in
// render.json. The backend renders the messages that are really sent.
export const MAX_SMS = 160
export const MAX_SUBJECT = 80
const MAX_EMAIL_BODY = 5000
export const PLACEHOLDER = '{{first_name}}'

export interface Message {
  variant: 'personalized' | 'neutral_missing_name' | 'neutral_too_long'
  text: string
  length: number
}

/** The messages one customer with this stored name would get. Nothing is trimmed. */
export function render(content: Content, name: string | null): { sms: Message; email: Message } {
  return {
    sms: message(content, name, ' ', content.sms_body, MAX_SMS),
    email: message(content, name, '\n\n', content.email_body, MAX_EMAIL_BODY),
  }
}

function message(content: Content, name: string | null, separator: string, body: string, limit: number): Message {
  const neutral = content.neutral_greeting + separator + body
  // Go's definitions of white space and control characters. String.trim differs slightly.
  const trimmed = name?.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '')
  if (!trimmed || /\p{Cc}/u.test(name!)) return { variant: 'neutral_missing_name', text: neutral, length: length(neutral) }
  // A function, because a replacement string would expand "$&" inside a name.
  const named = content.greeting.replace(PLACEHOLDER, () => trimmed) + separator + body
  if (length(named) > limit) return { variant: 'neutral_too_long', text: neutral, length: length(neutral) }
  return { variant: 'personalized', text: named, length: length(named) }
}

/**
 * The text around the name. The name itself is shown as a fixed token, so editing the
 * greeting cannot break it. While a draft is streamed the token may still be incomplete.
 */
export function splitGreeting(greeting: string): { before: string; after: string } {
  const at = greeting.indexOf(PLACEHOLDER)
  if (at >= 0) return { before: greeting.slice(0, at), after: greeting.slice(at + PLACEHOLDER.length) }
  let cut = PLACEHOLDER.length - 1
  while (cut > 0 && !greeting.endsWith(PLACEHOLDER.slice(0, cut))) cut--
  return { before: greeting.slice(0, greeting.length - cut), after: '' }
}

/** Puts exactly one name back. A pasted placeholder would be a second one. */
export const joinGreeting = (before: string, after: string) =>
  before.replaceAll(PLACEHOLDER, '') + PLACEHOLDER + after.replaceAll(PLACEHOLDER, '')

/** The neutral version is the one that must fit, because every longer name falls back to it. */
export const neutralSmsLength = (content: Content) => length(`${content.neutral_greeting} ${content.sms_body}`)
