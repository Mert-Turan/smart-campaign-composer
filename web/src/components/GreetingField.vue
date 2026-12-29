<script setup lang="ts">
import { computed, useId, useTemplateRef } from 'vue'
import { joinGreeting, splitGreeting } from '../lib/render.ts'

// The name is a fixed token between two ordinary text fields. It cannot be deleted or
// mistyped, and the stored greeting keeps its {{first_name}} form.
const props = defineProps<{ value: string; problem?: string; locked: boolean; writing: boolean }>()
const emit = defineEmits<{ edit: [text: string] }>()

const id = useId()
const parts = computed(() => splitGreeting(props.value))
const before = useTemplateRef('before')
const after = useTemplateRef('after')
const change = () => emit('edit', joinGreeting(before.value!.value, after.value!.value))

/** Arrow keys cross the token as if it were a character. */
function cross(event: KeyboardEvent, target: HTMLInputElement | null, position: number) {
  const { selectionStart, selectionEnd, value } = event.target as HTMLInputElement
  const edge = position === 0 ? value.length : 0
  if (!target || selectionStart !== edge || selectionEnd !== edge || event.shiftKey) return
  event.preventDefault()
  target.focus()
  target.setSelectionRange(position, position)
}
</script>

<template>
  <div class="field" role="group" :aria-labelledby="id" :aria-describedby="`${id}-help`">
    <p :id="id" class="label">Greeting with a name</p>
    <div class="box" :class="{ writing, locked, invalid: problem }" @mousedown.self.prevent="after?.focus()">
      <input
        ref="before"
        type="text"
        autocomplete="off"
        aria-label="Text before the name"
        :value="parts.before"
        :readonly="locked"
        :aria-invalid="!!problem"
        :aria-describedby="`${id}-help`"
        @input="change"
        @keydown.right="cross($event, after, 0)"
      />
      <span class="token">First name</span>
      <input
        ref="after"
        type="text"
        autocomplete="off"
        aria-label="Text after the name"
        :value="parts.after"
        :readonly="locked"
        :aria-invalid="!!problem"
        :aria-describedby="`${id}-help`"
        @input="change"
        @keydown.left="cross($event, before, before!.value.length)"
      />
    </div>
    <p :id="`${id}-help`" class="help" :class="{ error: problem }" aria-live="polite">
      {{ problem || 'Every customer sees their own name here.' }}
    </p>
  </div>
</template>

<style scoped>
.label {
  margin-bottom: 6px;
  font-weight: 600;
}
.box {
  display: flex;
  align-items: center;
  box-sizing: border-box;
  padding: 0 14px;
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  background: var(--surface);
  cursor: text;
  transition: border-color 150ms;
}
.box.locked {
  background: #fbfaf8;
}
.box.writing {
  border-color: var(--accent);
}
.box.invalid {
  border-color: var(--error);
}
.box:focus-within {
  outline: 2px solid var(--primary);
  outline-offset: 2px;
}
input {
  flex: 1 1 0;
  min-width: 14px;
  padding: 11px 0;
  border: 0;
  outline: none;
  background: none;
  color: var(--text);
  caret-color: var(--accent);
  font-size: 17px;
  line-height: 1.55;
}
@supports (field-sizing: content) {
  input {
    flex: 0 1 auto;
    field-sizing: content;
  }
}
.token {
  flex: none;
  margin: 0 3px;
  padding: 2px 9px;
  border-radius: 7px;
  background: var(--accent-soft);
  color: var(--primary-dark);
  font-size: 15px;
  font-weight: 600;
  cursor: default;
}
.help {
  margin-top: 5px;
  color: var(--muted);
  font-size: 14px;
}
.help.error {
  color: var(--error);
}
</style>
