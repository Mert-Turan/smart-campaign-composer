<script setup lang="ts">
import AppIcon from './AppIcon.vue'
</script>

<template>
  <!-- Every campaign uses both channels, so these are facts and not controls. -->
  <ul class="channels" aria-label="Channels">
    <li><AppIcon name="sms" />SMS</li>
    <li><AppIcon name="email" />Email</li>
  </ul>
</template>

<style scoped>
.channels {
  display: flex;
  margin: 0;
  padding: 0;
  list-style: none;
  font-weight: 600;
}
li {
  display: flex;
  align-items: center;
  gap: 9px;
}
li + li {
  margin-left: 20px;
  padding-left: 22px;
  border-left: 1px solid var(--border);
}
@media (max-width: 350px) {
  li {
    gap: 6px;
  }
  li + li {
    margin-left: 12px;
    padding-left: 12px;
  }
}
</style>
