<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import AppHeader from './components/AppHeader.vue'
import AppIcon from './components/AppIcon.vue'
import AudiencePanel from './components/AudiencePanel.vue'
import BriefComposer from './components/BriefComposer.vue'
import BriefSummary from './components/BriefSummary.vue'
import CampaignSummary from './components/CampaignSummary.vue'
import ContentEditor from './components/ContentEditor.vue'
import MessagePreview from './components/MessagePreview.vue'
import PaperPlane from './components/PaperPlane.vue'
import { morph } from './lib/morph.ts'
import { useAudiencePreview } from './lib/useAudiencePreview.ts'
import { useContentDraft } from './lib/useContentDraft.ts'
import { useServiceStatus } from './lib/useServiceStatus.ts'

const brief = ref('')
const { loading, failure, preview, analyze, invalidate } = useAudiencePreview(brief)
// Drafts belong to the campaign of the current preview. Without it they are discarded.
const {
  content, generating, saving, writing, saved, failure: contentFailure, problems, dirty, edited, generate, save, edit, cancel,
} = useContentDraft(computed(() => preview.value?.campaign_id))
const serviceUnavailable = useServiceStatus()

const contentOpen = ref(false)
const view = computed(() => (!preview.value ? 'brief' : contentOpen.value ? 'content' : 'audience'))
watch(preview, () => (contentOpen.value = false), { flush: 'sync' })

/** Generates only when there is nothing to come back to. */
function openContent() {
  contentOpen.value = true
  if (!saved.value) void generate()
}

const heading = useTemplateRef('heading')
const surface = useTemplateRef('surface')
const composer = useTemplateRef('composer')

const copy = computed(
  () =>
    ({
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
    })[view.value],
)

const announcement = computed(() => {
  if (loading.value) return 'Analyzing your audience.'
  if (generating.value) return 'Writing SMS and email drafts.'
  if (saving.value) return 'Saving your messages.'
  if (view.value === 'content') return saved.value && !dirty.value ? 'Messages saved and ready to edit.' : ''
  if (!preview.value) return ''
  const { matched_customers, planned_deliveries } = preview.value.audience
  return `Analysis finished. Matched customers: ${matched_customers}. Planned deliveries: ${planned_deliveries}.`
})

// Runs before the DOM changes, so the card's old box is still measurable.
watch(view, async (next) => {
  const from = surface.value?.getBoundingClientRect()
  await nextTick()
  if (next === 'brief') composer.value?.focus()
  else heading.value?.focus()
  if (surface.value && from) morph(surface.value, from)
})

// Drafts live only in this page, so warn before unsaved edits are closed.
const onLeave = (event: BeforeUnloadEvent) => dirty.value && event.preventDefault()
onMounted(() => window.addEventListener('beforeunload', onLeave))
onUnmounted(() => window.removeEventListener('beforeunload', onLeave))
</script>

<template>
  <AppHeader :current="view === 'content' ? 1 : 0" />
  <main :class="[view, { reviewing: view !== 'brief' }]">
    <PaperPlane :small="view !== 'brief'" :busy="loading || generating" />
    <div :key="view" class="intro">
      <p class="eyebrow">{{ copy.eyebrow }}</p>
      <h1 ref="heading" tabindex="-1">{{ copy.title }}</h1>
      <p class="lead">{{ copy.lead }}</p>
    </div>

    <p v-if="serviceUnavailable && !failure" class="service" role="status">
      <AppIcon name="alert" />The service isn’t ready. You can keep writing. We’ll check again every few seconds.
    </p>

    <CampaignSummary v-if="preview && view === 'content'" :preview="preview" @back="contentOpen = false" />

    <div class="cards">
      <section class="card morphing" :aria-label="view === 'content' ? 'Messages' : 'Campaign brief'">
        <div ref="surface" class="surface" />
        <ContentEditor
          v-if="view === 'content'"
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
          @edit="edit"
          @save="save"
          @generate="generate"
          @cancel="cancel"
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
        <section v-if="view === 'content'" key="content" class="card aside" aria-label="Preview">
          <MessagePreview :content="content" :saved="saved" :dirty="dirty" :generating="generating" />
        </section>
        <section v-else-if="preview" key="audience" class="card aside" aria-label="Audience preview">
          <AudiencePanel class="audience" :preview="preview" @edit="invalidate" @continue="openContent" />
        </section>
      </Transition>
    </div>

    <div class="footnote">
      <p><AppIcon name="shield" />{{ copy.note }}</p>
      <p v-if="view === 'brief'">English or Turkish</p>
    </div>
    <p class="visually-hidden" role="status">{{ announcement }}</p>
  </main>
</template>
