import { briefLength as length } from './brief.ts'
import type { Content } from './contentApi.ts'

// For the live preview only. backend/internal/content renders and validates the same way.
export const MAX_SMS = 160
export const MAX_SUBJECT = 80
export const PLACEHOLDER = '{{first_name}}'

/** The SMS and email one customer would get. An empty name asks for the neutral version. */
export function render(content: Content, name: string) {
  const trimmed = name.trim()
  // A function, because a replacement string would expand "$&" inside a name.
  const greeting = content.greeting.replace(PLACEHOLDER, () => trimmed)
  const named = `${greeting} ${content.sms_body}`
  const tooLong = trimmed !== '' && length(named) > MAX_SMS
  const sms = trimmed && !tooLong ? named : `${content.neutral_greeting} ${content.sms_body}`
  return {
    sms: sms.trim(),
    smsLength: length(sms),
    /** The name does not fit, so the SMS falls back to the neutral greeting. */
    smsTooLongWithName: tooLong,
    emailBody: `${trimmed ? greeting : content.neutral_greeting}\n\n${content.email_body}`.trim(),
  }
}

/** The neutral version is the one that must fit, because every longer name falls back to it. */
export const neutralSmsLength = (content: Content) => length(`${content.neutral_greeting} ${content.sms_body}`)
