<script setup lang="ts">
import AppIcon from './AppIcon.vue'

defineProps<{ title: string; detail: string; phrase?: string; canSelect?: boolean }>()
defineEmits<{ select: [] }>()
</script>

<template>
  <div class="notice" role="alert">
    <AppIcon name="alert" />
    <div>
      <p class="title">{{ title }}</p>
      <p v-if="phrase">
        Found in your brief: <q>{{ phrase }}</q>
        <button v-if="canSelect" type="button" class="link" @click="$emit('select')">Select it</button>
      </p>
      <p>{{ detail }}</p>
    </div>
  </div>
</template>

<style scoped>
.notice {
  display: flex;
  gap: 12px;
  padding: 14px 16px;
  border-radius: 12px;
  background: var(--error-soft);
  font-size: 15px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.icon {
  margin-top: 1px;
  color: var(--error);
}
.title {
  font-weight: 600;
}
q {
  font-weight: 600;
}
.link {
  margin-left: 4px;
  color: var(--error);
}
</style>
