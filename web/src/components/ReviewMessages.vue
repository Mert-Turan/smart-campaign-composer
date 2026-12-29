<script setup lang="ts">
import { computed } from 'vue'
import type { Revision, Tally } from '../lib/contentApi.ts'
import { render } from '../lib/render.ts'
import AppIcon from './AppIcon.vue'

const props = defineProps<{ revision: Revision; approved: boolean }>()

const EXAMPLE = 'Mert'
const named = computed(() => render(props.revision.content, EXAMPLE))
const neutral = computed(() => render(props.revision.content, null))
const number = (value: number) => value.toLocaleString('en-US')
const customers = (value: number) => `${number(value)} ${value === 1 ? 'customer' : 'customers'}`
const withoutName = (tally: Tally) => {
  const why = [
    tally.neutral_missing_name && `${number(tally.neutral_missing_name)} without a name on record`,
    tally.neutral_too_long && `${number(tally.neutral_too_long)} with a name that doesn’t fit`,
  ].filter(Boolean)
  const total = customers(tally.neutral_missing_name + tally.neutral_too_long)
  return why.length ? `${total}: ${why.join(', ')}` : total
}
</script>

<template>
  <div class="panel">
    <div class="title">
      <h2><AppIcon name="document" />Messages</h2>
      <p class="version">Version {{ revision.revision }}, {{ approved ? 'approved' : 'saved' }}</p>
    </div>

    <section aria-labelledby="review-sms">
      <h3 id="review-sms"><AppIcon name="sms" />SMS</h3>
      <p class="who"><strong>With a name</strong> {{ customers(revision.assignments.sms.personalized) }}</p>
      <p class="message-sms">{{ named.sms.text }}</p>
      <p class="who"><strong>Without a name</strong> {{ withoutName(revision.assignments.sms) }}</p>
      <p class="message-sms">{{ neutral.sms.text }}</p>
    </section>

    <section aria-labelledby="review-email">
      <h3 id="review-email"><AppIcon name="email" />Email</h3>
      <p class="who"><strong>With a name</strong> {{ customers(revision.assignments.email.personalized) }}</p>
      <div class="message-email">
        <p>{{ revision.content.email_subject }}</p>
        <p>{{ named.email.text }}</p>
      </div>
      <p class="who"><strong>Without a name</strong> {{ withoutName(revision.assignments.email) }}</p>
      <div class="message-email">
        <p>{{ revision.content.email_subject }}</p>
        <p>{{ neutral.email.text }}</p>
      </div>
    </section>
    <p class="example">{{ EXAMPLE }} is an example. Every customer gets their own name.</p>
  </div>
</template>

<style scoped>
.title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 4px 12px;
  margin-bottom: 18px;
}
.title h2 {
  margin: 0;
}
.version,
.example {
  color: var(--muted);
  font-size: 15px;
}
.example {
  margin-top: 20px;
  font-size: 14px;
}
section + section {
  margin-top: 26px;
  padding-top: 22px;
  border-top: 1px solid var(--border);
}
h3 {
  display: flex;
  align-items: center;
  gap: 9px;
  font-size: 18px;
}
.who {
  margin: 14px 0 6px;
  color: var(--muted);
  font-size: 15px;
}
.who strong {
  margin-right: 6px;
  color: var(--text);
  font-weight: 600;
}
</style>
