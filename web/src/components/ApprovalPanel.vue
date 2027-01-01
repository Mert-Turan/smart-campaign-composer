<script setup lang="ts">
import { computed } from 'vue'
import type { Failure } from '../lib/audienceApi.ts'
import type { Campaign } from '../lib/campaignApi.ts'
import { describeReviewFailure } from '../lib/failureText.ts'
import { dateTime } from '../lib/time.ts'
import AppIcon from './AppIcon.vue'
import FailureNotice from './FailureNotice.vue'

const props = defineProps<{
  campaign: Campaign
  busy: 'loading' | 'approving' | 'checking' | 'refreshing' | null
  failure: Failure | null
  refreshed: boolean
}>()
const emit = defineEmits<{ approve: []; recover: [] }>()

const audience = computed(() => props.campaign.preview.audience)
const number = (value: number) => value.toLocaleString('en-US')
const messages = computed(() => `${number(audience.value.planned_deliveries)} ${audience.value.planned_deliveries === 1 ? 'message' : 'messages'}`)
// These need another look at new data first, so approving again is not offered.
const recoveries: Record<string, string> = {
  audience_changed: 'Update the audience',
  content_changed: 'Load the newest messages',
  campaign_approved: 'Show delivery status',
  approval_unknown: 'Check again',
}
const recovery = computed(() => recoveries[props.failure?.code ?? ''])
const approve = () => {
  if (!props.busy) emit('approve')
}
</script>

<template>
  <div class="panel" :aria-busy="busy !== null">
    <h2><AppIcon name="shield" />Approve and send</h2>

    <p v-if="refreshed" class="refreshed" role="status"><strong>The audience was updated.</strong> Check the new numbers and messages before you approve.</p>

    <dl class="totals">
      <div>
        <dt>Planned deliveries</dt>
        <dd>{{ number(audience.planned_deliveries) }}</dd>
      </div>
      <div>
        <dt>Customers</dt>
        <dd>{{ number(audience.matched_customers) }}</dd>
      </div>
    </dl>
    <dl class="facts">
      <div>
        <dt>SMS</dt>
        <dd>{{ number(audience.eligible_sms) }}</dd>
      </div>
      <div>
        <dt>Email</dt>
        <dd>{{ number(audience.eligible_email) }}</dd>
      </div>
      <div>
        <dt>Offer</dt>
        <dd class="offer">{{ campaign.preview.offer.percent }}% discount</dd>
      </div>
    </dl>

    <h3>Targeting rules</h3>
    <ul>
      <li v-for="(condition, index) in campaign.preview.targeting.conditions" :key="index">{{ condition }}</li>
    </ul>
    <p class="counted">
      Audience counted on <time :datetime="campaign.preview.targeting.evaluated_at">{{ dateTime(campaign.preview.targeting.evaluated_at) }}</time>, your local time.
      If somebody no longer matches when you approve, you review the new numbers first.
    </p>

    <div class="next">
      <FailureNotice v-if="failure" v-bind="describeReviewFailure(failure)" />
      <button v-if="recovery" type="button" class="button primary" :disabled="busy !== null" @click="$emit('recover')">{{ recovery }}</button>
      <button v-else type="button" class="button primary" :class="{ loading: busy }" :aria-disabled="busy !== null" aria-describedby="approve-note" @click="approve">
        {{ busy === 'approving' ? 'Approving' : busy === 'checking' ? 'Checking the approval' : `Approve & send ${messages}` }}
      </button>
      <p v-if="busy === 'approving' || busy === 'checking'" class="note">
        {{ busy === 'checking' ? 'No answer yet. We’re looking up what was stored.' : 'Waiting for the answer.' }} If you leave this page, the approval still counts.
      </p>
      <p id="approve-note" class="note">
        {{ recovery ? 'This sends nothing.' : 'This can’t be undone.' }} The provider is simulated, so no real SMS or email is sent.
      </p>
    </div>
  </div>
</template>

<style scoped>
.refreshed {
  margin-bottom: 14px;
  padding: 12px 16px;
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  font-size: 15px;
}
dl {
  margin: 0;
}
dd {
  margin: 0;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.totals {
  display: grid;
  grid-template-columns: 1fr 1fr;
  padding: 18px 0;
  border-radius: 14px;
  background: var(--accent-soft);
}
.totals > div {
  display: flex;
  flex-direction: column-reverse;
  justify-content: flex-end;
  padding: 0 20px;
}
.totals > div + div {
  border-left: 1px solid #f3cfb6;
}
.totals dd {
  color: var(--primary-dark);
  font-size: 40px;
  font-weight: 700;
  line-height: 1.1;
  letter-spacing: -0.02em;
}
.facts {
  margin: 8px 0 20px;
}
.facts > div {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  padding: 9px 0;
}
.facts > div + div {
  border-top: 1px solid var(--border);
}
.facts dt {
  color: var(--muted);
}
.offer {
  color: var(--primary-dark);
}
h3 {
  font-size: 18px;
}
ul {
  display: grid;
  gap: 6px;
  margin: 10px 0 0;
  padding-left: 18px;
  color: var(--text-soft);
  font-size: 15px;
  overflow-wrap: anywhere;
}
li::marker {
  color: var(--primary);
}
.counted {
  margin-top: 12px;
  color: var(--muted);
  font-size: 14px;
}
.next {
  display: grid;
  gap: 10px;
  margin-top: 24px;
}
.note {
  color: var(--muted);
  font-size: 14px;
  text-align: center;
}
</style>
