<script setup lang="ts">
import { computed, ref, useTemplateRef } from 'vue'
import type { Failure } from '../lib/audienceApi.ts'
import { describeFailure } from '../lib/failureText.ts'
import { EXAMPLE_BRIEF, MAX_BRIEF_LENGTH, briefLength, briefProblem } from '../lib/brief.ts'
import AppIcon from './AppIcon.vue'
import ChannelList from './ChannelList.vue'
import ConfirmStrip from './ConfirmStrip.vue'
import FailureNotice from './FailureNotice.vue'

const props = defineProps<{ loading: boolean; failure: Failure | null }>()
const emit = defineEmits<{ analyze: []; cancel: [] }>()
const brief = defineModel<string>({ required: true })

const field = useTemplateRef('field')
const confirmation = useTemplateRef('confirmation')
const confirmingExample = ref(false)
const attempted = ref(false)

const length = computed(() => briefLength(brief.value))
const problem = computed(() => briefProblem(brief.value))
const hint = computed(() => {
  if (problem.value === 'too_long') {
    const over = length.value - MAX_BRIEF_LENGTH
    return `Shorten the brief by ${over.toLocaleString('en-US')} ${over === 1 ? 'character' : 'characters'}.`
  }
  // An untouched field is not an error. Spaces alone, or pressing the button, are.
  if (problem.value === 'empty' && (attempted.value || brief.value !== '')) return 'Write a brief to analyze its audience.'
  return ''
})
const phraseStart = computed(() => (props.failure?.phrase ? brief.value.indexOf(props.failure.phrase) : -1))

function submit() {
  if (props.loading) return
  if (confirmingExample.value) return confirmation.value?.focus() // answer the open question first
  attempted.value = true
  if (problem.value) field.value?.focus()
  else emit('analyze')
}

function useExample() {
  if (briefProblem(brief.value) === 'empty' || brief.value === EXAMPLE_BRIEF) return replaceWithExample()
  confirmingExample.value = true
}
function replaceWithExample() {
  brief.value = EXAMPLE_BRIEF
  closeConfirmation()
}
function closeConfirmation() {
  confirmingExample.value = false
  focus()
}

function selectPhrase() {
  const start = phraseStart.value
  field.value?.focus()
  field.value?.setSelectionRange(start, start + props.failure!.phrase!.length)
}

function focus() {
  field.value?.focus()
}
defineExpose({ focus })
</script>

<template>
  <form class="composer" novalidate :aria-busy="loading" @submit.prevent="submit">
    <div class="top">
      <h2><label for="brief">Campaign brief</label></h2>
      <button type="button" class="link" :disabled="loading || confirmingExample" @click="useExample">
        <AppIcon name="document" />Use example brief
      </button>
    </div>

    <ConfirmStrip
      v-if="confirmingExample"
      ref="confirmation"
      class="confirm"
      question="Replace your brief with the example?"
      keep="Keep my brief"
      confirm="Replace it"
      @keep="closeConfirmation"
      @confirm="replaceWithExample"
    />

    <textarea
      id="brief"
      ref="field"
      v-model="brief"
      rows="4"
      :readonly="loading || confirmingExample"
      :aria-invalid="hint !== ''"
      aria-describedby="brief-hint brief-count"
      placeholder="Try “Send a friendly 30% discount reminder to Istanbul customers who added an item to their cart in the last 30 days and did not purchase.”"
    />
    <div class="below">
      <p id="brief-hint" class="hint" aria-live="polite">{{ hint }}</p>
      <p id="brief-count" class="count" :class="{ over: problem === 'too_long' }">
        {{ length.toLocaleString('en-US') }} / {{ MAX_BRIEF_LENGTH.toLocaleString('en-US') }}
        <span class="visually-hidden">characters</span>
      </p>
    </div>

    <FailureNotice
      v-if="failure"
      class="failure"
      v-bind="describeFailure(failure)"
      :phrase="failure.phrase"
      :can-select="phraseStart >= 0"
      @select="selectPhrase"
    />

    <div class="actions" :class="{ loading }">
      <ChannelList />
      <div class="buttons">
        <button v-if="loading" type="button" class="link" @click="$emit('cancel')">Cancel</button>
        <!-- aria-disabled keeps the button focusable, so pressing it can explain what is missing. -->
        <button type="submit" class="button primary" :aria-disabled="loading || confirmingExample || problem !== null" :class="{ loading }">
          <template v-if="loading"><span class="spinner" aria-hidden="true" />Analyzing audience</template>
          <template v-else>Analyze audience<AppIcon name="arrow" /></template>
        </button>
      </div>
    </div>
  </form>
</template>

<style scoped>
.top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 4px 16px;
  padding: 24px 32px 0;
}
h2 {
  font-size: 18px;
}
.confirm {
  margin: 12px 32px 0;
}
textarea {
  display: block;
  box-sizing: border-box;
  width: calc(100% - 32px);
  min-height: 136px;
  max-height: 60vh;
  margin: 14px 16px 0;
  padding: 10px 16px;
  border: 0;
  border-radius: 12px;
  background: none;
  color: var(--text);
  caret-color: var(--accent);
  font-size: 20px;
  line-height: 1.7;
  resize: vertical;
  field-sizing: content;
}
@supports (field-sizing: content) {
  textarea {
    resize: none; /* it grows with the text */
  }
}
textarea::placeholder {
  color: var(--placeholder);
  opacity: 1;
}
textarea:focus {
  background: #fdfcfa;
}
textarea:read-only {
  color: var(--muted);
}
.below {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  padding: 8px 32px 18px;
  font-size: 14px;
}
.hint {
  color: var(--error);
}
.count {
  color: var(--muted);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.count.over {
  color: var(--error);
  font-weight: 600;
}
.failure {
  margin: 0 32px 20px;
}
.actions {
  position: relative;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 18px 30px 18px 32px;
  border-top: 1px solid var(--border);
}
.actions.loading::before {
  content: '';
  position: absolute;
  top: -1px;
  left: 0;
  width: 30%;
  height: 2px;
  background: var(--accent);
  animation: sweep 1.3s ease-in-out infinite alternate;
}
@keyframes sweep {
  to {
    left: 70%;
  }
}
.buttons {
  display: flex;
  align-items: center;
  gap: 20px;
}
.spinner {
  width: 17px;
  height: 17px;
  border: 2px solid rgb(255 255 255 / 0.4);
  border-top-color: #fff;
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to {
    rotate: 1turn;
  }
}
@media (max-width: 600px) {
  .top {
    padding: 18px 16px 0;
  }
  .confirm,
  .failure {
    margin-inline: 16px;
  }
  textarea {
    width: calc(100% - 16px);
    min-height: 190px;
    margin: 8px 8px 0;
    padding: 8px;
    font-size: 18px;
    line-height: 1.6;
  }
  .below {
    padding: 8px 16px 14px;
  }
  .actions {
    padding: 16px;
  }
  .buttons {
    flex: 1 1 100%;
    flex-direction: column-reverse;
    gap: 4px;
  }
  .buttons .button {
    width: 100%;
  }
}
</style>
