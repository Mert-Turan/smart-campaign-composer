<script setup lang="ts">
import { onMounted, onUnmounted, useId, useTemplateRef } from 'vue'

// An inline question before work is lost. Focus starts on the safe answer.
defineProps<{ question: string; keep: string; confirm: string }>()
const emit = defineEmits<{ keep: []; confirm: [] }>()

const id = useId()
const keepButton = useTemplateRef('keepButton')
const focus = () => keepButton.value?.focus()
defineExpose({ focus })

// Escape works wherever focus is: a click elsewhere may have moved it.
const onKeydown = (event: KeyboardEvent) => event.key === 'Escape' && emit('keep')
onMounted(() => {
  focus()
  window.addEventListener('keydown', onKeydown)
})
onUnmounted(() => window.removeEventListener('keydown', onKeydown))
</script>

<template>
  <div class="confirm" role="group" :aria-labelledby="id">
    <p :id="id">{{ question }}</p>
    <button ref="keepButton" type="button" class="link" @click="$emit('keep')">{{ keep }}</button>
    <button type="button" class="link" @click="$emit('confirm')">{{ confirm }}</button>
  </div>
</template>

<style scoped>
.confirm {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 20px;
  padding: 8px 16px;
  border-radius: 12px;
  background: var(--accent-soft);
  font-size: 15px;
}
p {
  margin-right: auto;
}
</style>
