import type { AudienceChanges, Failure } from './audienceApi'
import type { Approval } from './useCampaign'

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
  model_busy: { title: 'The language model is busy', detail: 'Your brief is still here. Wait a minute, then analyze it again.' },
  model_misconfigured: { title: 'The language model isn’t set up correctly', detail: 'Trying again won’t help. Ask whoever runs this server to check the model settings.' },
  model_declined: { title: 'The language model declined this brief', detail: 'Rephrase it, then analyze it again.' },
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
  model_busy: { title: 'The language model is busy', detail: 'Your text is unchanged. Wait a minute, then try again.' },
  model_misconfigured: { title: byCode.model_misconfigured.title, detail: byCode.model_misconfigured.detail },
  model_declined: { title: 'The language model declined to write these drafts', detail: 'Generate them again, or go back and change the brief.' },
  interrupted: { title: 'The connection was lost while writing', detail: 'Generate the drafts again.' },
  generation_superseded: { title: 'Another generation took over', detail: 'Drafts for this campaign were requested somewhere else.' },
  content_changed: { title: 'A newer version of these messages exists', detail: 'It couldn’t be loaded. Your text is still here. Save again to see the newer version.' },
  campaign_approved: { title: 'This campaign is already approved', detail: 'Its messages can no longer change.' },
  campaign_not_found: { title: 'This audience preview has expired', detail: 'Go back, edit the brief and analyze it again.' },
  network: { title: byCode.network.title, detail: 'Your text is unchanged. Check your connection, then try again.' },
}

/** Field messages carry the backend's explanations, so this text is always our own. */
export function describeContentFailure({ code }: Failure): { title: string; detail: string } {
  return byContentCode[code] ?? { title: byCode[code]?.title ?? 'That didn’t work', detail: again }
}

const patience = 'Wait a moment, then try again.'

const byReviewCode: Record<string, { title: string; detail: string }> = {
  content_changed: { title: 'Newer messages were saved', detail: 'You reviewed an older version. Load the newest one and check it before you approve.' },
  campaign_approved: { title: 'This campaign is already approved', detail: 'Load its delivery status.' },
  audience_empty: { title: 'Nobody in this audience can be messaged', detail: 'Go back and edit the brief.' },
  content_missing: { title: 'There are no saved messages yet', detail: 'Go back and generate the drafts.' },
  invalid_content: { title: 'The messages no longer pass our checks', detail: 'Go back, edit them and save again.' },
  campaign_not_found: { title: 'This campaign doesn’t exist', detail: 'Check the address, or start with a new brief.' },
  network: { title: 'The server didn’t answer', detail: 'Check your connection, then try again.' },
  // The approval may have been stored, so neither text claims that nothing was sent.
  approval_unconfirmed: { title: 'We couldn’t confirm your approval', detail: 'The campaign isn’t marked as approved so far. You can approve it again. Nobody gets a message twice.' },
  approval_unknown: { title: 'We don’t know yet if your approval went through', detail: 'The server can’t be reached, and sending may have started. Check again when you’re back online.' },
}

/** For an approval whose campaign is not on the screen. Only a refusal proves that nothing was sent. */
export function describeApproval({ phase, messages }: Pick<Approval, 'phase' | 'messages'>): { title: string; detail: string } {
  const what = `${messages.toLocaleString('en-US')} ${messages === 1 ? 'message' : 'messages'}`
  switch (phase) {
    case 'approving':
    case 'checking':
      return { title: `Confirming your approval of ${what}`, detail: 'Leaving the page didn’t cancel it. Sending may already have started.' }
    case 'approved':
      return { title: 'Your campaign is approved', detail: `Its ${what} are on their way.` }
    case 'already_approved': // in another tab, maybe with other messages
      return { title: 'This campaign was already approved', detail: 'Another version was approved before yours. Open the campaign to see what is being sent.' }
    case 'refused':
      return { title: 'Your approval was refused', detail: `Nothing was sent. Open the campaign with ${what} to see what changed.` }
    case 'unconfirmed':
      return { title: byReviewCode.approval_unconfirmed.title, detail: `The campaign with ${what} isn’t marked as approved so far. Open it to see its current state.` }
    default:
      return { title: byReviewCode.approval_unknown.title, detail: `The server can’t be reached, and the ${what} may already be on their way.` }
  }
}

/** For opening, refreshing and approving a stored campaign. */
export function describeReviewFailure({ code, changes }: Failure): { title: string; detail: string } {
  if (code === 'audience_changed') {
    return {
      title: 'The audience changed since you reviewed it',
      detail: `${changes ? describeChanges(changes) : 'It was updated in the meantime.'} Nothing was sent. Update the audience and check the new numbers.`,
    }
  }
  return byReviewCode[code] ?? { title: byCode[code]?.title ?? 'That didn’t work', detail: patience }
}

function describeChanges({ left_segment: left, consent_withdrawn: withdrawn, name_changed: renamed }: AudienceChanges): string {
  const people = (n: number, one: string, many: string) => (n ? [`${n.toLocaleString('en-US')} ${n === 1 ? `customer ${one}` : `customers ${many}`}.`] : [])
  return [
    ...people(left, 'no longer matches the rules', 'no longer match the rules'),
    ...people(withdrawn, 'withdrew consent', 'withdrew consent'),
    ...people(renamed, 'has a different name now', 'have different names now'),
  ].join(' ')
}

const reasons: Record<string, string> = {
  consent_withdrawn: 'consent was withdrawn',
  customer_deleted: 'the customer no longer exists',
  purchased: 'the customer bought something',
  cart_unavailable: 'the cart is empty or unknown',
  provider_rejected: 'the provider refused the message',
  retries_exhausted: 'the provider never gave a clear answer',
  provider_unreachable: 'the provider did not confirm or deny it',
  expired: 'it could not be sent within a day',
  idempotency_conflict: 'the provider has a different message under the same key',
}

export const describeReason = (reason: string) => reasons[reason] ?? 'no reason was recorded'
