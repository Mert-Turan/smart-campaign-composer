<script setup lang="ts">
import type { AudiencePreview } from '../lib/audienceApi.ts'
import AppIcon from './AppIcon.vue'

defineProps<{ preview: AudiencePreview; back: string; disabled: boolean }>()
defineEmits<{ back: [] }>()
const number = (value: number) => value.toLocaleString('en-US')
</script>

<template>
  <div class="summary">
    <button type="button" class="link" :disabled="disabled" @click="$emit('back')"><AppIcon name="back" />{{ back }}</button>
    <dl>
      <div>
        <dt>Customers</dt>
        <dd>{{ number(preview.audience.matched_customers) }}</dd>
      </div>
      <div>
        <dt>SMS</dt>
        <dd>{{ number(preview.audience.eligible_sms) }}</dd>
      </div>
      <div>
        <dt>Emails</dt>
        <dd>{{ number(preview.audience.eligible_email) }}</dd>
      </div>
      <div>
        <dt>Offer</dt>
        <dd class="offer">{{ preview.offer.percent }}% discount</dd>
      </div>
      <div v-if="preview.content_preferences.length">
        <dt>Preferences</dt>
        <dd>{{ preview.content_preferences.join(' · ') }}</dd>
      </div>
    </dl>
  </div>
</template>

<style scoped>
.summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 32px;
  margin-top: 28px;
}
dl {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 28px;
  margin: 0;
}
dl > div {
  display: flex;
  gap: 8px;
}
dt {
  color: var(--muted);
}
dd {
  margin: 0;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.offer {
  color: var(--primary-dark);
}
@media (max-width: 600px) {
  dl {
    gap: 4px 20px;
  }
}
</style>
