// The rules for addresses. They decide where a campaign may be shown and never change it:
// opening an address loads data and nothing else.
const steps = ['audience', 'content', 'review', 'delivery'] as const
export type Step = (typeof steps)[number]

/** Without an id this is the brief. A campaign without a step opens where work continues. */
export interface Address {
  id: string | null
  step: Step | null
}

export const home: Address = { id: null, step: null }

/** Anything unknown is the brief. */
export function parseAddress(path: string): Address {
  const [, id, last] = path.match(/^\/campaigns\/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})(?:\/([a-z]+))?\/?$/) ?? []
  if (!id) return home
  return { id, step: steps.find((step) => step === last) ?? null }
}

export const formatAddress = ({ id, step }: Address) => (id ? `/campaigns/${id}${step ? `/${step}` : ''}` : '/')

/** The step to show for the one that was asked for. */
export function allowedStep(asked: Step | null, campaign: { saved: boolean; approved: boolean; undecided?: boolean }): Step {
  if (campaign.approved) return 'delivery' // approved content never becomes editable again
  if (campaign.undecided) return 'review' // nothing may be edited until the approval is known
  if (!campaign.saved) return asked === 'content' ? 'content' : 'audience'
  if (asked === 'delivery') return 'review'
  return asked ?? 'content'
}
