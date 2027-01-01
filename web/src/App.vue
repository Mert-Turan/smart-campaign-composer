<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import AppHeader from './components/AppHeader.vue'
import AppIcon from './components/AppIcon.vue'
import ApprovalNotices from './components/ApprovalNotices.vue'
import ApprovalPanel from './components/ApprovalPanel.vue'
import AudiencePanel from './components/AudiencePanel.vue'
import BriefComposer from './components/BriefComposer.vue'
import BriefSummary from './components/BriefSummary.vue'
import CampaignSummary from './components/CampaignSummary.vue'
import ContentEditor from './components/ContentEditor.vue'
import DeliveryProgress from './components/DeliveryProgress.vue'
import FailureNotice from './components/FailureNotice.vue'
import MessagePreview from './components/MessagePreview.vue'
import PaperPlane from './components/PaperPlane.vue'
import ReviewMessages from './components/ReviewMessages.vue'
import type { Campaign } from './lib/campaignApi.ts'
import { describeReviewFailure } from './lib/failureText.ts'
import { allowedStep, home, type Address } from './lib/navigation.ts'
import { morph } from './lib/morph.ts'
import { useAudiencePreview } from './lib/useAudiencePreview.ts'
import { useCampaign } from './lib/useCampaign.ts'
import { useContentDraft } from './lib/useContentDraft.ts'
import { useNavigation } from './lib/useNavigation.ts'
import { useServiceStatus } from './lib/useServiceStatus.ts'

const brief = ref('')
const { loading, failure, preview, analyze, invalidate, restore } = useAudiencePreview(brief)
// Drafts and the review belong to the campaign of the current preview.
const campaignId = computed(() => preview.value?.campaign_id)
const {
  content, generating, saving, writing, saved, failure: contentFailure, problems, newer, dirty, edited, generate, save, edit, cancel, adopt, offer, resolve,
} = useContentDraft(campaignId)
const { campaign, failure: reviewFailure, busy, refreshed, lost, updatedAt, approvals, open, approve, recover, recheck, dismiss, undecided, clear } = useCampaign()
const { unavailable: serviceUnavailable, mode } = useServiceStatus()

const { address, go } = useNavigation(mayLeave, arrive)
const step = computed(() => address.value.step ?? 'audience')
const opening = ref(false)
const view = computed(() => {
  if (opening.value) return 'opening'
  if (!preview.value) return 'brief'
  if (!campaignId.value) return 'audience' // nobody can be messaged, so nothing was stored
  if (address.value.id !== campaignId.value) return 'brief'
  return step.value === 'delivery' ? 'review' : step.value
})
const approved = computed(() => step.value === 'delivery' && !!campaign.value?.approved_at)

watch(campaignId, (id) => campaign.value?.campaign_id !== id && clear(), { flush: 'sync' })
// However this page learns about an approval, only the delivery can be shown afterwards.
watch(
  () => campaign.value?.approved_at && campaign.value.campaign_id,
  (id) => id && id === address.value.id && go({ id, step: 'delivery' }, true),
  { flush: 'sync' },
)

/** Takes over what the backend has stored, unless that would touch unsaved edits. */
function show(stored: Campaign) {
  brief.value = stored.brief
  if (!preview.value || stored.preview.targeting.evaluated_at !== preview.value.targeting.evaluated_at) restore(stored.preview)
  if (stored.content && (!dirty.value || stored.approved_at)) adopt(stored.content)
}

/** Saved work can be reopened from its address. Unsaved edits cannot. */
function mayLeave(to: Address) {
  return !dirty.value || to.id === campaignId.value || confirm('Leave this campaign? Your unsaved changes will be lost.')
}

/** After Back or Forward. This loads what an address shows and never changes a campaign. */
function arrive(to: Address) {
  visit++
  opening.value = false
  if (!to.id) {
    clear()
    invalidate()
  } else if (to.id !== campaignId.value) {
    invalidate()
    void openAddress(to)
  } else {
    const waiting = !!undecided(to.id)
    const allowed = allowedStep(to.step, { saved: !!saved.value, approved: !!campaign.value?.approved_at, undecided: waiting })
    if (waiting && campaign.value) go({ id: to.id, step: 'review' }, true)
    else if (allowed === 'review' && !reviewBlocked.value) void openReview(true)
    else go({ id: to.id, step: allowed === 'review' ? 'content' : allowed }, true)
  }
}

/** From a notice. The address decides the step, so this only loads. */
function openCampaign(id: string) {
  const to: Address = { id, step: 'review' }
  if (!mayLeave(to)) return
  invalidate()
  go(to)
  void openAddress(to)
}
const elsewhere = computed(() => approvals.value.filter((a) => a.id !== campaign.value?.campaign_id || view.value !== 'review'))

let visit = 0
/** Opens a stored campaign at the step it allows. */
async function openAddress({ id, step: asked }: Address) {
  if (!id) return
  const mine = ++visit
  opening.value = true
  clear()
  const stored = await open(id)
  if (mine !== visit) return
  if (stored) {
    show(stored)
    go({ id, step: campaignId.value ? allowedStep(asked, { saved: !!stored.content, approved: !!stored.approved_at, undecided: !!undecided(id) }) : 'audience' }, true)
  } else if (reviewFailure.value?.code === 'campaign_not_found') {
    go(home, true)
  }
  opening.value = false
}
onMounted(() => (address.value.id ? openAddress(address.value) : go(home, true)))

async function analyzeBrief() {
  clear() // also the failure of an address that could not be opened
  await analyze()
  if (campaignId.value) go({ id: campaignId.value, step: 'audience' })
}

/** Generates only because the marketer asked to continue, and only if there is nothing to come back to. */
function openContent() {
  if (!campaignId.value) return
  go({ id: campaignId.value, step: 'content' })
  if (!saved.value && !newer.value) void generate()
}

const reviewBlocked = computed(() => {
  if (generating.value) return 'Wait until the drafts are finished.'
  if (newer.value) return 'Choose a version first.'
  if (!saved.value) return 'Generate the drafts first.'
  return dirty.value || saving.value ? 'Save your changes first.' : ''
})

/**
 * Shows the stored campaign, which is what an approval refers to. The editor is locked
 * meanwhile. `back` means that the address already names the review.
 */
async function openReview(back = false) {
  const mine = visit
  const id = campaignId.value
  if (!id || reviewBlocked.value) return
  opening.value = back && !campaign.value
  const stored = await open(id)
  if (mine !== visit) return // moved on meanwhile
  opening.value = false
  if (stored?.approved_at) return show(stored) // the address already says delivery
  if (stored?.content && stored.content.revision !== saved.value?.revision) {
    offer(stored.content) // somebody saved meanwhile. Decide on the messages before the review.
  } else if (stored?.content) {
    show(stored)
    return go({ id, step: 'review' }, back)
  }
  if (back) go({ id, step: 'content' }, true)
}
async function recoverReview() {
  const stored = await recover()
  if (!stored) return
  show(stored)
  if (!campaignId.value) go({ id: stored.campaign_id, step: 'audience' }, true)
}
// Approved in another tab: there is nothing left to edit here.
watch(contentFailure, async (now) => {
  if (now?.code !== 'campaign_approved' || !campaignId.value) return
  const stored = await open(campaignId.value)
  if (stored?.approved_at) show(stored)
})

function editBrief() {
  invalidate()
  go(home)
}
function restart() {
  brief.value = ''
  editBrief()
}

const heading = useTemplateRef('heading')
const surface = useTemplateRef('surface')
const composer = useTemplateRef('composer')

const copy = computed(() => {
  if (approved.value) {
    return {
      eyebrow: 'Campaign delivery',
      title: 'Your campaign is approved',
      lead: 'Follow each delivery here. You can reload or close this page at any time.',
      note: 'Consent and cart are checked again before every message.',
    }
  }
  return {
    opening: { eyebrow: 'Campaign', title: 'Opening your campaign', lead: 'Loading what was saved.', note: '' },
    brief: {
      eyebrow: 'New campaign',
      title: 'Start with a brief',
      lead: 'Tell us who to reach, what to offer and how you want to sound.',
      note: 'Preview your audience first. Nothing is sent until you approve.',
    },
    audience: {
      eyebrow: 'Audience preview',
      title: 'Review your audience',
      lead: 'Check the targeting rules and channel counts before drafting your messages.',
      note: 'Consent is checked per channel. Nothing is sent until you approve.',
    },
    content: {
      eyebrow: 'Campaign content',
      title: 'Edit your messages',
      lead: 'Check both versions of each message, with and without a name.',
      note: 'Every save is checked against your offer and the length limits. Nothing is sent until you approve.',
    },
    review: {
      eyebrow: 'Review and send',
      title: 'Check before you send',
      lead: 'This is exactly what your customers will get.',
      note: 'Audience, names and consent are checked again when you approve.',
    },
  }[view.value]
})

const announcement = computed(() => {
  if (loading.value) return 'Analyzing your audience.'
  if (generating.value) return 'Writing SMS and email drafts.'
  if (saving.value) return 'Saving your messages.'
  if (view.value === 'content') return saved.value && !dirty.value ? 'Messages saved and ready to edit.' : ''
  if (view.value === 'review') {
    if (busy.value === 'approving') return 'Approving the campaign.'
    if (busy.value === 'checking') return 'No answer yet. Checking if the campaign was approved.'
    // Only the milestones: a running count would talk over everything else.
    return { draft: '', queued: 'Campaign approved.', sending: 'Sending.', completed: 'Delivery completed.', completed_with_failures: 'Delivery completed with failures.' }[
      campaign.value?.state ?? 'draft'
    ]
  }
  if (!preview.value) return ''
  const { matched_customers, planned_deliveries } = preview.value.audience
  return `Analysis finished. Matched customers: ${matched_customers}. Planned deliveries: ${planned_deliveries}.`
})

// Runs before the DOM changes, so the card's old box is still measurable.
watch([view, approved], async ([next]) => {
  const from = surface.value?.getBoundingClientRect()
  await nextTick()
  if (next === 'brief') composer.value?.focus()
  else heading.value?.focus()
  if (surface.value && from) morph(surface.value, from)
})

// Saved work can be reopened, so warn only before unsaved edits are closed.
const onLeave = (event: BeforeUnloadEvent) => dirty.value && event.preventDefault()
onMounted(() => window.addEventListener('beforeunload', onLeave))
onUnmounted(() => window.removeEventListener('beforeunload', onLeave))
</script>

<template>
  <AppHeader :mode="mode" :current="view === 'content' ? 1 : view === 'review' ? 2 : 0" />
  <main :class="[view, { reviewing: view !== 'brief' && view !== 'opening', approved }]">
    <PaperPlane :small="view !== 'brief'" :busy="loading || generating || busy === 'approving' || busy === 'checking' || (approved && campaign?.state === 'sending')" />
    <div :key="view + approved" class="intro">
      <p class="eyebrow">{{ copy.eyebrow }}</p>
      <h1 ref="heading" tabindex="-1">{{ copy.title }}</h1>
      <p class="lead">{{ copy.lead }}</p>
    </div>

    <p v-if="serviceUnavailable && !failure" class="service" role="status">
      <AppIcon name="alert" />The service isn’t ready. You can keep writing. We’ll check again every few seconds.
    </p>
    <ApprovalNotices class="notices" :approvals="elsewhere" @open="openCampaign" @check="recheck" @dismiss="dismiss" />
    <div v-if="view === 'brief' && reviewFailure" class="opening-failure">
      <FailureNotice v-bind="describeReviewFailure(reviewFailure)" />
      <button v-if="address.id" type="button" class="link" @click="openAddress(address)">Open the campaign again</button>
    </div>

    <CampaignSummary v-if="preview && view === 'content'" :preview="preview" back="Back to audience" :disabled="busy !== null" @back="go({ id: campaignId!, step: 'audience' })" />
    <button v-if="view === 'review' && !approved" type="button" class="link back" :disabled="busy !== null" @click="go({ id: campaignId!, step: 'content' })">
      <AppIcon name="back" />Back to messages
    </button>

    <div v-if="view !== 'opening'" class="cards">
      <section class="card morphing" :aria-label="view === 'content' || view === 'review' ? 'Messages' : 'Campaign brief'">
        <div ref="surface" class="surface" />
        <ReviewMessages v-if="view === 'review' && campaign?.content" class="settle" :revision="campaign.content" :approved="approved" />
        <ContentEditor
          v-else-if="view === 'content'"
          class="settle"
          :content="content"
          :ready="saved !== null"
          :generating="generating"
          :saving="saving"
          :dirty="dirty"
          :busy="busy !== null"
          :edited="edited"
          :writing="writing"
          :failure="contentFailure"
          :problems="problems"
          :newer="newer"
          @edit="edit"
          @save="save"
          @generate="generate"
          @cancel="cancel"
          @resolve="resolve"
        />
        <BriefSummary v-else-if="preview" class="settle" :brief="brief" :preview="preview" :loses-edits="edited" @edit="editBrief" />
        <BriefComposer
          v-else
          ref="composer"
          v-model="brief"
          class="settle"
          :loading="loading"
          :failure="failure"
          @analyze="analyzeBrief"
          @cancel="invalidate"
        />
      </section>
      <!-- Moving on must respond at once, so the second panel animates in but not out. -->
      <Transition name="enter" @leave="(_, done) => done()">
        <section v-if="view === 'review' && campaign" :key="approved ? 'delivery' : 'approval'" class="card aside" :aria-label="approved ? 'Delivery' : 'Approval'">
          <DeliveryProgress v-if="campaign.progress" :campaign="campaign" :progress="campaign.progress" :lost="lost" :updated-at="updatedAt" @restart="restart" />
          <ApprovalPanel v-else :campaign="campaign" :busy="busy" :failure="reviewFailure" :refreshed="refreshed" @approve="approve" @recover="recoverReview" />
        </section>
        <section v-else-if="view === 'content'" key="content" class="card aside" aria-label="Preview">
          <MessagePreview :content="content" :saved="saved" :dirty="dirty" :generating="generating" :blocked="busy ? 'Opening the review.' : reviewBlocked" @review="openReview()" />
          <FailureNotice v-if="reviewFailure" class="review-failure" v-bind="describeReviewFailure(reviewFailure)" />
        </section>
        <section v-else-if="preview" key="audience" class="card aside" aria-label="Audience preview">
          <AudiencePanel class="audience" :preview="preview" @edit="editBrief" @continue="openContent" />
        </section>
      </Transition>
    </div>

    <div v-if="copy.note" class="footnote">
      <p><AppIcon name="shield" />{{ copy.note }}</p>
      <p v-if="view === 'brief'">English or Turkish</p>
    </div>
    <p class="visually-hidden" role="status">{{ announcement }}</p>
  </main>
</template>

<style scoped>
.notices:not(:empty) {
  margin-top: 24px;
}
.back {
  margin-top: 28px;
}
.opening-failure {
  display: grid;
  justify-items: start;
  gap: 10px;
  margin-top: 24px;
}
.review-failure {
  margin: 0 30px 30px;
}
</style>
