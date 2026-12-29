<script setup lang="ts">
import { computed } from 'vue'
import type { AudiencePreview } from '../lib/audienceApi.ts'
import AppIcon from './AppIcon.vue'

const props = defineProps<{ preview: AudiencePreview }>()
defineEmits<{ continue: []; edit: [] }>()

const outcomes = {
  eligible: { label: 'Eligible', title: '', detail: '' },
  no_matches: {
    label: 'No matches',
    title: 'No customers match these rules',
    detail: 'There is nobody to write to yet. Try a longer time window or another city.',
  },
  no_consent: {
    label: 'No consent',
    title: 'Nobody here can be messaged',
    detail: 'Customers match, but none of them consented to SMS or email. Try a longer time window or another city.',
  },
}
const outcome = computed(() => outcomes[props.preview.status])
const number = (value: number) => value.toLocaleString('en-US')
const checkedAt = computed(() =>
  new Date(props.preview.targeting.evaluated_at).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' }),
)
</script>

<template>
  <div class="panel">
    <div class="title">
      <h2><AppIcon name="people" />Audience preview</h2>
      <p class="status" :class="preview.status">{{ outcome.label }}</p>
    </div>

    <dl class="totals">
      <div>
        <dt>Matched customers<small>Unique people</small></dt>
        <dd>{{ number(preview.audience.matched_customers) }}</dd>
      </div>
      <div>
        <dt>Planned deliveries<small>SMS and email added up</small></dt>
        <dd>{{ number(preview.audience.planned_deliveries) }}</dd>
      </div>
    </dl>
    <dl class="channels">
      <div>
        <dt><AppIcon name="sms" />Eligible for SMS</dt>
        <dd>{{ number(preview.audience.eligible_sms) }}</dd>
      </div>
      <div>
        <dt><AppIcon name="email" />Eligible for email</dt>
        <dd>{{ number(preview.audience.eligible_email) }}</dd>
      </div>
    </dl>

    <h3>Targeting rules</h3>
    <ul class="rules">
      <li v-for="(condition, index) in preview.targeting.conditions" :key="index"><AppIcon name="check" />{{ condition }}</li>
    </ul>
    <p class="checked">
      Counted on <time :datetime="preview.targeting.evaluated_at">{{ checkedAt }}</time>, your local time
    </p>

    <div v-if="preview.status === 'eligible'" class="next">
      <button type="button" class="button primary" @click="$emit('continue')">Continue to content<AppIcon name="arrow" /></button>
    </div>
    <div v-else class="next blocked">
      <p class="reason"><strong>{{ outcome.title }}</strong>{{ outcome.detail }}</p>
      <button type="button" class="button primary" @click="$emit('edit')"><AppIcon name="pencil" />Edit brief</button>
    </div>
  </div>
</template>

<style scoped>
.title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  margin-bottom: 18px;
}
.title h2 {
  margin: 0;
}
.status {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 14px;
  border-radius: 99px;
  background: #f1efe9;
  font-size: 15px;
  font-weight: 600;
}
.status::before {
  content: '';
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: currentColor;
}
.status.eligible {
  background: var(--success-soft);
  color: var(--success);
}
dl {
  display: grid;
  grid-template-columns: 1fr 1fr;
  margin: 0;
}
dd {
  margin: 0;
  font-variant-numeric: tabular-nums;
}
.totals {
  padding: 20px 0;
  border-radius: 14px;
  background: var(--accent-soft);
}
.totals > div {
  display: flex;
  flex-direction: column-reverse;
  justify-content: flex-end;
  padding: 0 26px;
}
.totals > div + div {
  border-left: 1px solid #f3cfb6;
}
.totals dd {
  color: var(--primary-dark);
  font-size: 46px;
  font-weight: 700;
  line-height: 1.1;
  letter-spacing: -0.02em;
}
small {
  display: block;
  color: var(--muted);
  font-size: 14px;
}
.channels {
  gap: 14px;
  margin: 14px 0 26px;
}
.channels > div {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 12px 18px 12px 15px;
  border: 1px solid var(--border);
  border-radius: 12px;
}
.channels dt {
  display: flex;
  align-items: center;
  gap: 9px;
}
.channels .icon {
  color: var(--muted);
}
.channels dd {
  font-size: 22px;
  font-weight: 700;
}
h3 {
  font-size: 18px;
}
.rules {
  display: grid;
  gap: 8px;
  margin: 12px 0 0;
  padding: 0;
  list-style: none;
  color: var(--text-soft);
  overflow-wrap: anywhere;
}
.rules li {
  display: flex;
  gap: 12px;
}
.rules .icon {
  width: 17px;
  height: 24px;
  color: var(--primary);
}
.checked {
  margin: 12px 0 22px 29px;
  color: var(--muted);
  font-size: 14px;
}
.next {
  display: grid;
  gap: 10px;
  margin-top: auto;
}
.blocked {
  gap: 16px;
  padding-top: 18px;
  border-top: 1px solid var(--border);
}
.reason strong {
  display: block;
}
@media (max-width: 600px) {
  .totals > div {
    padding: 0 16px;
  }
  .totals dd {
    font-size: 38px;
  }
}
@media (max-width: 480px) {
  .channels {
    grid-template-columns: 1fr;
    gap: 8px;
  }
}
</style>
