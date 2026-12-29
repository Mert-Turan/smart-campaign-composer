<script setup lang="ts">
import type { Revision } from '../lib/contentApi.ts'
import { PLACEHOLDER, render } from '../lib/render.ts'

// The marketer decides between two versions after seeing both. Neither is lost before that.
defineProps<{ revision: Revision; cause: 'changed' | 'finished'; hasDraft: boolean }>()
defineEmits<{ resolve: [choice: 'newer' | 'mine'] }>()
</script>

<template>
  <div class="newer" role="alert">
    <p>
      <strong>{{ cause === 'changed' ? 'A newer version was saved somewhere else' : 'The server had already finished these drafts' }}</strong>
      <template v-if="cause === 'finished'">They were stored just before you stopped or lost the connection. </template>
      <template v-if="hasDraft">Your text is still below. Compare the two and choose one.</template>
    </p>
    <details :open="!hasDraft">
      <summary>Version {{ revision.revision }}</summary>
      <dl>
        <dt>SMS</dt>
        <dd>{{ render(revision.content, null).sms.text }}</dd>
        <dt>Greeting with a name</dt>
        <dd>{{ revision.content.greeting.replace(PLACEHOLDER, '[First name]') }}</dd>
        <dt>Subject</dt>
        <dd>{{ revision.content.email_subject }}</dd>
        <dt>Email</dt>
        <dd>{{ render(revision.content, null).email.text }}</dd>
      </dl>
    </details>
    <div class="choices">
      <button type="button" class="link" @click="$emit('resolve', 'newer')">Use version {{ revision.revision }}</button>
      <button v-if="hasDraft" type="button" class="link" @click="$emit('resolve', 'mine')">Keep my text</button>
    </div>
  </div>
</template>

<style scoped>
.newer {
  display: grid;
  gap: 10px;
  padding: 14px 16px;
  border-radius: 12px;
  background: var(--accent-soft);
  font-size: 15px;
}
strong {
  display: block;
}
summary {
  font-weight: 600;
  cursor: pointer;
}
dl {
  display: grid;
  gap: 2px;
  margin: 8px 0 0;
}
dt {
  color: var(--muted);
  font-size: 14px;
}
dd {
  margin: 0 0 6px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.choices {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 24px;
}
</style>
