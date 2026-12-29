import type { Failure } from './audienceApi'

const byCriterion: Record<string, Record<string, string>> = {
  ambiguous_targeting: {
    city: 'Add a city',
    time_window: 'Clarify the time window',
    cart_activity: 'Clarify the cart activity',
    purchase_state: 'Clarify the purchase condition',
  },
  unsupported_criteria: {
    city: 'This city targeting isn’t supported',
    time_window: 'This time window isn’t supported',
    cart_activity: 'This cart activity isn’t supported',
    purchase_state: 'This purchase condition isn’t supported',
    channel: 'Check the channels',
    other: 'Check the wording',
  },
}

const retry = 'Your brief is still here. Wait a moment, then analyze it again.'

const byCode: Record<string, { title: string; detail: string }> = {
  ambiguous_targeting: { title: 'The audience isn’t clear yet', detail: 'Describe who to reach more precisely.' },
  unsupported_criteria: { title: 'Part of this brief isn’t supported', detail: 'Remove or rephrase it.' },
  invalid_discount: { title: 'Check the discount', detail: 'State one discount in digits.' },
  invalid_request: { title: 'This brief can’t be read', detail: 'Shorten it or remove unusual characters, then analyze it again.' },
  model_unavailable: { title: 'The language model didn’t respond', detail: retry },
  invalid_model_output: { title: 'The brief couldn’t be interpreted reliably', detail: 'Analyze it again. If this keeps happening, use simpler wording.' },
  audience_unavailable: { title: 'The audience couldn’t be counted', detail: retry },
  network: { title: 'The server didn’t answer', detail: 'Your brief is still here. Check your connection, then analyze it again.' },
  service_unavailable: { title: 'The service isn’t available right now', detail: retry },
  unexpected_response: { title: 'The server sent an unexpected response', detail: retry },
}

// Only these messages are written for the marketer. invalid_request, for one, can describe JSON.
const explainedByBackend = ['ambiguous_targeting', 'unsupported_criteria', 'invalid_discount']

export function describeFailure({ code, message, criterion }: Failure): { title: string; detail: string } {
  const known = byCode[code] ?? { title: 'The analysis didn’t finish', detail: retry }
  return {
    title: byCriterion[code]?.[criterion ?? ''] ?? known.title,
    detail: (explainedByBackend.includes(code) && message) || known.detail,
  }
}

const again = 'Your text is unchanged. Wait a moment, then try again.'

const byContentCode: Record<string, { title: string; detail: string }> = {
  invalid_content: { title: 'Some fields need a change', detail: 'Fix the marked fields, then save again.' },
  invalid_model_output: { title: 'The drafts didn’t pass our checks', detail: 'They were not kept. Generate them again.' },
  model_unavailable: { title: 'The language model didn’t finish the drafts', detail: again },
  interrupted: { title: 'The connection was lost while writing', detail: 'The unfinished drafts were not kept. Generate them again.' },
  generation_superseded: { title: 'Another generation took over', detail: 'Drafts for this campaign were requested somewhere else.' },
  content_changed: { title: 'A newer version of these messages exists', detail: 'Your text is still here. Save again to replace the newer version with it.' },
  campaign_not_found: { title: 'This audience preview has expired', detail: 'Go back, edit the brief and analyze it again.' },
  network: { title: byCode.network.title, detail: 'Your text is unchanged. Check your connection, then try again.' },
}

/** Field messages carry the backend's explanations, so this text is always our own. */
export function describeContentFailure({ code }: Failure): { title: string; detail: string } {
  return byContentCode[code] ?? { title: byCode[code]?.title ?? 'That didn’t work', detail: again }
}
