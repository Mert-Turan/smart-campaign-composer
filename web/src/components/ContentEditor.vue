<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef } from 'vue'
import type { Failure, Problem } from '../lib/audienceApi.ts'
import { briefLength as length } from '../lib/brief.ts'
import type { Content, ContentField, Revision } from '../lib/contentApi.ts'
import { describeContentFailure } from '../lib/failureText.ts'
import { MAX_SMS, MAX_SUBJECT, neutralSmsLength } from '../lib/render.ts'
import AppIcon from './AppIcon.vue'
import ConfirmStrip from './ConfirmStrip.vue'
import FailureNotice from './FailureNotice.vue'
import GreetingField from './GreetingField.vue'
import MessageField from './MessageField.vue'
import NewerVersion from './NewerVersion.vue'

const props = defineProps<{
  content: Content
  /** A complete draft exists. */
  ready: boolean
  generating: boolean
  saving: boolean
  dirty: boolean
  /** Another step is opening, so nothing may change underneath it. */
  busy: boolean
  edited: boolean
  writing: ContentField | null
  failure: Failure | null
  problems: Problem[]
  newer: { revision: Revision; cause: 'changed' | 'finished' } | null
}>()
const emit = defineEmits<{ edit: [field: ContentField, text: string]; save: []; generate: []; cancel: []; resolve: [choice: 'newer' | 'mine'] }>()

const confirming = ref(false)
const confirmation = useTemplateRef('confirmation')
const regenerateButton = useTemplateRef('regenerateButton')

const state = computed(() => {
  if (props.generating) return 'Writing drafts'
  if (props.newer) return 'Two versions'
  if (!props.ready) return 'No drafts yet'
  if (props.saving) return 'Saving'
  return props.dirty ? 'Unsaved changes' : 'Saved'
})
const locked = computed(() => props.generating || props.busy || !props.ready || confirming.value)

const field = (name: ContentField) => ({
  value: props.content[name],
  locked: locked.value,
  writing: props.writing === name,
  problem: props.problems.find((problem) => problem.field === name)?.message,
  onEdit: (text: string) => emit('edit', name, text),
})

function regenerate() {
  if (props.edited) confirming.value = true
  else emit('generate')
}
async function keep() {
  confirming.value = false
  await nextTick()
  regenerateButton.value?.focus()
}
function replace() {
  confirming.value = false
  emit('generate')
}
function save() {
  if (confirming.value) confirmation.value?.focus() // answer the open question first
  else if (props.dirty && !props.saving && !props.busy && !props.newer) emit('save')
}
</script>

<template>
  <form class="panel" novalidate :aria-busy="generating || saving" @submit.prevent="save">
    <div class="title">
      <h2><AppIcon name="pencil" />Messages</h2>
      <p class="state" :class="{ active: generating || saving }">{{ state }}</p>
    </div>

    <FailureNotice v-if="failure" class="notice" v-bind="describeContentFailure(failure)" />

    <NewerVersion v-if="newer" class="notice" v-bind="newer" :has-draft="ready" @resolve="$emit('resolve', $event)" />

    <section class="pair" aria-label="Greeting">
      <GreetingField v-bind="field('greeting')" />
      <MessageField label="Greeting without a name" v-bind="field('neutral_greeting')" note="Used when a name is missing or too long." />
    </section>

    <section aria-labelledby="sms-title">
      <h3 id="sms-title"><AppIcon name="sms" />SMS</h3>
      <MessageField
        label="SMS text"
        v-bind="field('sms_body')"
        :rows="3"
        :length="neutralSmsLength(content)"
        :limit="MAX_SMS"
        note="Counted with the greeting without a name."
      />
    </section>

    <section aria-labelledby="email-title">
      <h3 id="email-title"><AppIcon name="email" />Email</h3>
      <MessageField label="Subject" v-bind="field('email_subject')" :length="length(content.email_subject)" :limit="MAX_SUBJECT" />
      <MessageField label="Email text" v-bind="field('email_body')" :rows="7" />
    </section>

    <ConfirmStrip
      v-if="confirming"
      ref="confirmation"
      question="New drafts replace your edited messages."
      keep="Keep my messages"
      confirm="Replace them"
      @keep="keep"
      @confirm="replace"
    />
    <div class="actions">
      <button v-if="generating" type="button" class="link" @click="$emit('cancel')">Cancel</button>
      <button v-else-if="ready" ref="regenerateButton" type="button" class="link" :disabled="saving || busy || confirming || !!newer" @click="regenerate">
        Generate new drafts
      </button>
      <button v-if="!ready && !generating" type="button" class="button primary" :disabled="busy" @click="$emit('generate')">Generate drafts</button>
      <button v-else type="submit" class="button primary" :class="{ loading: saving }" :aria-disabled="!dirty || saving || busy || generating || confirming || !!newer">
        {{ saving ? 'Saving' : 'Save changes' }}
      </button>
    </div>
  </form>
</template>

<style scoped>
.title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 18px;
}
.title h2 {
  margin: 0;
}
.state {
  color: var(--muted);
  font-size: 15px;
}
.state.active {
  color: var(--primary-dark);
  font-weight: 600;
}
.notice {
  margin-bottom: 18px;
}
section {
  display: grid;
  gap: 14px;
}
section + section {
  margin-top: 22px;
  padding-top: 20px;
  border-top: 1px solid var(--border);
}
.pair {
  grid-template-columns: 1fr 1fr;
  gap: 14px 18px;
}
h3 {
  display: flex;
  align-items: center;
  gap: 9px;
  font-size: 18px;
}
.confirm {
  margin-top: 20px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 12px 24px;
  margin-top: 22px;
}
.actions .link {
  margin-right: auto;
}
@media (max-width: 600px) {
  .pair {
    grid-template-columns: 1fr;
  }
  .actions {
    flex-direction: column-reverse;
    align-items: stretch;
  }
  .actions .link {
    justify-content: center;
    margin: 0;
  }
}
</style>
