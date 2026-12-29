<script setup lang="ts">
import { computed, useId } from 'vue'

const props = defineProps<{
  label: string
  value: string
  length?: number
  limit?: number
  note?: string
  problem?: string
  rows?: number
  locked: boolean
  writing: boolean
}>()
const emit = defineEmits<{ edit: [text: string] }>()

const id = useId()
const over = computed(() => (props.limit ? (props.length ?? 0) - props.limit : 0))
// The backend decides on saving. The limit is also shown here, so it is visible while typing.
const error = computed(() => (over.value > 0 ? `Shorten this by ${over.value} ${over.value === 1 ? 'character' : 'characters'}.` : props.problem))
const attributes = computed(() => ({
  id,
  value: props.value,
  readonly: props.locked,
  'aria-invalid': !!error.value,
  'aria-describedby': `${id}-help`,
  class: { writing: props.writing },
}))
const onInput = (event: Event) => emit('edit', (event.target as HTMLInputElement | HTMLTextAreaElement).value)
</script>

<template>
  <div class="field">
    <div class="line">
      <label :for="id">{{ label }}</label>
      <span v-if="limit" class="count" :class="{ over: over > 0 }">{{ length }} / {{ limit }}<span class="visually-hidden"> characters</span></span>
    </div>
    <textarea v-if="rows" v-bind="attributes" :rows="rows" @input="onInput" />
    <input v-else v-bind="attributes" type="text" autocomplete="off" @input="onInput" />
    <p :id="`${id}-help`" class="help" :class="{ error }" aria-live="polite">{{ error || note }}</p>
  </div>
</template>

<style scoped>
.line {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 6px;
}
label {
  font-weight: 600;
}
.count {
  color: var(--muted);
  font-size: 14px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.count.over {
  color: var(--error);
  font-weight: 600;
}
input,
textarea {
  display: block;
  box-sizing: border-box;
  width: 100%;
  padding: 11px 14px;
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  background: var(--surface);
  color: var(--text);
  caret-color: var(--accent);
  font-size: 17px;
  line-height: 1.55;
  transition: border-color 150ms;
}
textarea {
  resize: vertical;
  field-sizing: content;
}
@supports (field-sizing: content) {
  textarea {
    resize: none;
  }
}
textarea[rows='3'] {
  min-height: 102px;
}
textarea[rows='7'] {
  min-height: 208px;
}
input:read-only,
textarea:read-only {
  background: #fbfaf8;
}
.writing {
  border-color: var(--accent);
}
[aria-invalid='true'] {
  border-color: var(--error);
}
.help {
  margin-top: 5px;
  color: var(--muted);
  font-size: 14px;
}
.help:empty {
  display: none;
}
.help.error {
  color: var(--error);
}
</style>
