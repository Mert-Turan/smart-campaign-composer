<script setup lang="ts">
import { computed } from 'vue'
import type { Campaign, Progress, Tally } from '../lib/campaignApi.ts'
import { describeReason } from '../lib/failureText.ts'
import AppIcon from './AppIcon.vue'

// Every number is a count of stored delivery results. Nothing here runs on a timer.
const props = defineProps<{ campaign: Campaign; progress: Progress; lost: boolean }>()
defineEmits<{ restart: [] }>()

const labels = {
  draft: '',
  queued: 'Queued',
  sending: 'Sending',
  completed: 'Completed',
  completed_with_failures: 'Completed with failures',
}
const number = (value: number) => value.toLocaleString('en-US')
const sum = (key: keyof Tally) => props.progress.sms[key] + props.progress.email[key]
const rows = computed(() =>
  (
    [
      ['accepted', 'Accepted'],
      ['pending', 'Pending'],
      ['skipped', 'Skipped'],
      ['failed', 'Failed'],
      ['unknown', 'Unknown'],
    ] as const
  ).filter(([key]) => key !== 'unknown' || sum(key) > 0),
)
const finished = computed(() => sum('total') - sum('pending'))
const share = computed(() => (sum('total') ? finished.value / sum('total') : 0))
const approvedAt = computed(() => new Date(props.campaign.approved_at!).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' }))
</script>

<template>
  <div class="panel">
    <div class="title">
      <h2><AppIcon name="people" />Delivery</h2>
      <p class="state" :class="progress.state">{{ labels[progress.state] }}</p>
    </div>
    <p class="done"><strong>{{ number(finished) }}</strong> of {{ number(sum('total')) }} finished</p>
    <div class="track" aria-hidden="true"><div :style="{ transform: `scaleX(${share})` }" /></div>

    <table>
      <thead>
        <tr>
          <th scope="col"><span class="visually-hidden">Result</span></th>
          <th scope="col">SMS</th>
          <th scope="col">Email</th>
          <th scope="col">Total</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="[key, label] in rows" :key="key">
          <th scope="row">{{ label }}</th>
          <td>{{ number(progress.sms[key]) }}</td>
          <td>{{ number(progress.email[key]) }}</td>
          <td class="total">{{ number(sum(key)) }}</td>
        </tr>
      </tbody>
    </table>
    <ul v-if="progress.outcomes.length">
      <li v-for="outcome in progress.outcomes" :key="outcome.status + outcome.reason">
        {{ number(outcome.count) }} {{ outcome.status }}: {{ describeReason(outcome.reason) }}
      </li>
    </ul>
    <p v-if="lost" class="note" role="status">Live updates are interrupted. Delivery continues, and this page reconnects by itself.</p>
    <p class="note">
      Approved {{ approvedAt }}. Accepted means that the simulated provider took the message, not that a person received it.
    </p>
    <button type="button" class="button secondary" @click="$emit('restart')">Start a new campaign</button>
  </div>
</template>

<style scoped>
.title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  margin-bottom: 14px;
}
.title h2 {
  margin: 0;
}
.state {
  padding: 4px 14px;
  border-radius: 99px;
  background: var(--accent-soft);
  color: var(--primary-dark);
  font-size: 15px;
  font-weight: 600;
}
.state.completed {
  background: var(--success-soft);
  color: var(--success);
}
.state.completed_with_failures {
  background: var(--error-soft);
  color: var(--error);
}
.done strong {
  font-size: 40px;
  font-weight: 700;
  line-height: 1.1;
  letter-spacing: -0.02em;
}
.track {
  height: 8px;
  margin: 10px 0 14px;
  overflow: hidden;
  border-radius: 99px;
  background: #f1efe9;
}
.track div {
  height: 100%;
  background: var(--accent);
  transform-origin: 0 0;
  transition: transform 300ms var(--ease);
}
table {
  width: 100%;
  border-collapse: collapse;
}
th,
td {
  padding: 9px 0;
  font-weight: 400;
  text-align: right;
  font-variant-numeric: tabular-nums;
}
th:first-child {
  text-align: left;
}
thead th {
  color: var(--muted);
  font-size: 14px;
}
tbody tr {
  border-top: 1px solid var(--border);
}
.total {
  font-weight: 600;
}
ul {
  display: grid;
  gap: 4px;
  margin: 10px 0 0;
  padding-left: 18px;
  font-size: 15px;
}
.note {
  margin-top: 12px;
  color: var(--muted);
  font-size: 14px;
}
.button {
  margin-top: 20px;
}
</style>
