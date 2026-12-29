<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import AppHeader from './components/AppHeader.vue'
import AppIcon from './components/AppIcon.vue'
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
import { morph } from './lib/morph.ts'
import { useAudiencePreview } from './lib/useAudiencePreview.ts'
import { useCampaign } from './lib/useCampaign.ts'
import { useContentDraft } from './lib/useContentDraft.ts'
import { useServiceStatus } from './lib/useServiceStatus.ts'

const brief = ref('')
const { loading, failure, preview, analyze, invalidate, restore } = useAudiencePreview(brief)
// Drafts and the review belong to the campaign of the current preview.
const campaignId = computed(() => preview.value?.campaign_id)
const {
  content, generating, saving, writing, saved, failure: contentFailure, problems, newer, dirty, edited, generate, save, edit, cancel, adopt, offer, resolve,
} = useContentDraft(campaignId)
const { campaign, failure: reviewFailure, busy, refreshed, lost, open, approve, recover, clear } = useCampaign()
const serviceUnavailable = useServiceStatus()

const step = ref<'audience' | 'content' | 'review'>('audience')
const opening = ref(false)
const view = computed(() => {
  if (opening.value) return 'opening'
  return preview.value ? step.value : 'brief'
})
const approved = computed(() => step.value === 'review' && !!campaign.value?.approved_at)

const idInAddress = () => location.pathname.match(/^\/campaigns\/([0-9a-f-]{36})$/)?.[1]

watch(
  campaignId,
  (id) => {
    step.value = 'audience'
    if (campaign.value?.campaign_id !== id) clear()
    // The address reopens the campaign after a reload.
    if (!opening.value || id) history.replaceState(null, '', id ? `/campaigns/${id}` : '/')
  },
  { flush: 'sync' },
)

/** Takes over what the backend has stored, unless that would touch unsaved edits. */
function show(stored: Campaign) {
  brief.value = stored.brief
  if (!preview.value || stored.preview.targeting.evaluated_at !== preview.value.targeting.evaluated_at) restore(stored.preview)
  if (stored.content && (!dirty.value || stored.approved_at)) adopt(stored.content)
}

onMounted(async () => {
  const id = idInAddress()
  if (!id) return
  opening.value = true
  const stored = await open(id)
  if (stored) {
    show(stored)
    if (campaignId.value && stored.content) step.value = stored.approved_at ? 'review' : 'content'
  }
  opening.value = false
})

/** Generates only when there is nothing to come back to. */
function openContent() {
  step.value = 'content'
  if (!saved.value && !newer.value) void generate()
}

const reviewBlocked = computed(() => {
  if (generating.value) return 'Wait until the drafts are finished.'
  if (newer.value) return 'Choose a version first.'
  if (!saved.value) return 'Generate the drafts first.'
  return dirty.value || saving.value ? 'Save your changes first.' : ''
})

/** Shows the stored campaign, which is what an approval refers to. */
async function openReview() {
  if (!campaignId.value) return
  const stored = await open(campaignId.value)
  if (!stored?.content) return
  if (!stored.approved_at && saved.value && stored.content.revision !== saved.value.revision) {
    offer(stored.content) // somebody saved meanwhile. Decide on the messages before the review.
    return
  }
  show(stored)
  step.value = 'review'
}
async function recoverReview() {
  const stored = await recover()
  if (!stored) return
  show(stored)
  if (campaignId.value) step.value = 'review'
}
// Approved in another tab: there is nothing left to edit here.
watch(contentFailure, (now) => now?.code === 'campaign_approved' && void openReview())

function restart() {
  brief.value = ''
  invalidate()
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
  <AppHeader :current="view === 'content' ? 1 : view === 'review' ? 2 : 0" />
  <main :class="[view, { reviewing: view !== 'brief' && view !== 'opening', approved }]">
    <PaperPlane :small="view !== 'brief'" :busy="loading || generating || busy === 'approving' || (approved && campaign?.state === 'sending')" />
    <div :key="view + approved" class="intro">
      <p class="eyebrow">{{ copy.eyebrow }}</p>
      <h1 ref="heading" tabindex="-1">{{ copy.title }}</h1>
      <p class="lead">{{ copy.lead }}</p>
    </div>

    <p v-if="serviceUnavailable && !failure" class="service" role="status">
      <AppIcon name="alert" />The service isn’t ready. You can keep writing. We’ll check again every few seconds.
    </p>
    <FailureNotice v-if="view === 'brief' && reviewFailure" class="opening-failure" v-bind="describeReviewFailure(reviewFailure)" />

    <CampaignSummary v-if="preview && view === 'content'" :preview="preview" back="Back to audience" @back="step = 'audience'" />
    <button v-if="view === 'review' && !approved" type="button" class="link back" :disabled="busy === 'approving'" @click="step = 'content'">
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
        <BriefSummary v-else-if="preview" class="settle" :brief="brief" :preview="preview" :loses-edits="edited" @edit="invalidate" />
        <BriefComposer
          v-else
          ref="composer"
          v-model="brief"
          class="settle"
          :loading="loading"
          :failure="failure"
          @analyze="analyze"
          @cancel="invalidate"
        />
      </section>
      <!-- Moving on must respond at once, so the second panel animates in but not out. -->
      <Transition name="enter" @leave="(_, done) => done()">
        <section v-if="view === 'review' && campaign" :key="approved ? 'delivery' : 'approval'" class="card aside" :aria-label="approved ? 'Delivery' : 'Approval'">
          <DeliveryProgress v-if="campaign.progress" :campaign="campaign" :progress="campaign.progress" :lost="lost" @restart="restart" />
          <ApprovalPanel v-else :campaign="campaign" :busy="busy" :failure="reviewFailure" :refreshed="refreshed" @approve="approve" @recover="recoverReview" />
        </section>
        <section v-else-if="view === 'content'" key="content" class="card aside" aria-label="Preview">
          <MessagePreview :content="content" :saved="saved" :dirty="dirty" :generating="generating" :blocked="reviewBlocked" @review="openReview" />
          <FailureNotice v-if="reviewFailure" class="review-failure" v-bind="describeReviewFailure(reviewFailure)" />
        </section>
        <section v-else-if="preview" key="audience" class="card aside" aria-label="Audience preview">
          <AudiencePanel class="audience" :preview="preview" @edit="invalidate" @continue="openContent" />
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
.back {
  margin-top: 28px;
}
.opening-failure {
  margin-top: 24px;
}
.review-failure {
  margin: 0 30px 30px;
}
</style>
