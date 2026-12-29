<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Content, Revision, Tally } from '../lib/contentApi.ts'
import { MAX_SMS, render } from '../lib/render.ts'
import AppIcon from './AppIcon.vue'

const props = defineProps<{ content: Content; saved: Revision | null; dirty: boolean; generating: boolean }>()

const named = ref(true)
const exampleName = ref('Zeynep')
const message = computed(() => render(props.content, named.value ? exampleName.value : ''))

const neutral = (tally: Tally) => tally.neutral_missing_name + tally.neutral_too_long
const reason = ({ neutral_missing_name: missing, neutral_too_long: long }: Tally) =>
  [missing && `${missing.toLocaleString('en-US')} no name`, long && `${long.toLocaleString('en-US')} name too long`].filter(Boolean).join(', ')
</script>

<template>
  <div class="panel">
    <h2><AppIcon name="document" />Preview</h2>

    <fieldset class="versions">
      <legend class="visually-hidden">Version</legend>
      <label><input v-model="named" type="radio" name="version" :value="true" /><span>With a name</span></label>
      <label><input v-model="named" type="radio" name="version" :value="false" /><span>Without a name</span></label>
    </fieldset>
    <label v-if="named" class="example">
      Example name
      <input v-model="exampleName" type="text" maxlength="200" autocomplete="off" />
    </label>

    <!-- Names and drafts are plain text everywhere, never HTML. -->
    <section aria-label="SMS preview">
      <p class="channel">SMS <span>{{ message.smsLength }} / {{ MAX_SMS }}</span></p>
      <p class="bubble">{{ message.sms }}</p>
      <p v-if="named && message.smsTooLongWithName" class="note">This name doesn’t fit, so the customer gets the SMS without a name.</p>
    </section>
    <section aria-label="Email preview">
      <p class="channel">Email</p>
      <div class="email">
        <p class="subject">{{ content.email_subject }}</p>
        <p class="body">{{ message.emailBody }}</p>
      </div>
    </section>

    <div v-if="saved && !generating" class="who">
      <h3>Who gets which version</h3>
      <table>
        <thead>
          <tr>
            <th scope="col"><span class="visually-hidden">Channel</span></th>
            <th scope="col">With a name</th>
            <th scope="col">Without</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(tally, channel) in saved.assignments" :key="channel">
            <th scope="row">{{ channel === 'sms' ? 'SMS' : 'Email' }}</th>
            <td>{{ tally.personalized.toLocaleString('en-US') }}</td>
            <td>
              {{ neutral(tally).toLocaleString('en-US') }}<small v-if="neutral(tally)">{{ reason(tally) }}</small>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-if="dirty" class="note">These counts are for the last saved version.</p>
    </div>

    <div class="next">
      <button type="button" class="button primary" disabled aria-describedby="review-note">Continue to review<AppIcon name="arrow" /></button>
      <p id="review-note" class="note">Approval and sending aren’t available yet.</p>
    </div>
  </div>
</template>

<style scoped>
.versions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  margin: 0;
  padding: 4px;
  border: 0;
  border-radius: 12px;
  background: #f1efe9;
}
.versions input {
  position: absolute;
  opacity: 0;
}
.versions span {
  display: block;
  padding: 7px 8px;
  border-radius: 9px;
  color: var(--muted);
  font-size: 15px;
  font-weight: 600;
  text-align: center;
  cursor: pointer;
}
.versions :checked + span {
  background: var(--surface);
  box-shadow: 0 1px 2px rgb(70 45 20 / 0.14);
  color: var(--text);
}
.versions :focus-visible + span {
  outline: 2px solid var(--primary);
  outline-offset: 1px;
}
.example {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 12px;
  color: var(--muted);
  font-size: 15px;
  white-space: nowrap;
}
.example input {
  flex: 1;
  box-sizing: border-box;
  min-width: 0;
  padding: 7px 12px;
  border: 1px solid var(--border-strong);
  border-radius: 9px;
  background: var(--surface);
  color: var(--text);
  font: inherit;
}
section {
  margin-top: 20px;
}
.channel {
  display: flex;
  justify-content: space-between;
  margin-bottom: 6px;
  color: var(--muted);
  font-size: 14px;
  font-variant-numeric: tabular-nums;
}
.bubble,
.email {
  min-height: 24px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.bubble {
  padding: 13px 16px;
  border-radius: 18px 18px 18px 5px;
  background: var(--accent-soft);
}
.email {
  border: 1px solid var(--border);
  border-radius: 14px;
}
.subject {
  min-height: 24px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--border);
  font-weight: 600;
}
.body {
  min-height: 96px;
  padding: 14px 16px 18px;
}
.note {
  margin-top: 8px;
  color: var(--muted);
  font-size: 14px;
}
.who {
  margin-top: 26px;
}
h3 {
  font-size: 18px;
}
table {
  width: 100%;
  margin-top: 6px;
  border-collapse: collapse;
}
th,
td {
  padding: 8px 0;
  text-align: right;
  vertical-align: top;
  font-variant-numeric: tabular-nums;
}
th:first-child {
  text-align: left;
}
thead th {
  color: var(--muted);
  font-size: 14px;
  font-weight: 400;
}
tbody tr {
  border-top: 1px solid var(--border);
}
tbody th {
  font-weight: 400;
}
td {
  font-weight: 600;
}
small {
  display: block;
  color: var(--muted);
  font-size: 13px;
  font-weight: 400;
}
.next {
  margin-top: 24px;
}
.next .button {
  width: 100%;
}
.next .note {
  text-align: center;
}
</style>
