<script setup lang="ts">
import type { Approval } from '../lib/useCampaign.ts'
import { describeApproval } from '../lib/failureText.ts'
import AppIcon from './AppIcon.vue'

// Approvals given in this tab whose campaign is not on the screen.
defineProps<{ approvals: readonly Approval[] }>()
defineEmits<{ open: [id: string]; check: [id: string]; dismiss: [id: string] }>()
</script>

<template>
  <!-- The region exists before its content, so a change is announced. -->
  <div class="approvals" role="status">
    <div v-for="approval in approvals" :key="approval.id" class="approval" :class="approval.phase">
      <AppIcon :name="approval.phase === 'approved' ? 'shield' : 'alert'" />
      <div>
        <p class="title">{{ describeApproval(approval).title }}</p>
        <p>{{ describeApproval(approval).detail }}</p>
      </div>
      <p class="actions">
        <button v-if="approval.phase === 'unknown'" type="button" class="link" @click="$emit('check', approval.id)">Check again</button>
        <button type="button" class="link" @click="$emit('open', approval.id)">{{ approval.phase === 'approved' ? 'Follow delivery' : 'Open campaign' }}</button>
        <button v-if="!['approving', 'checking', 'unknown'].includes(approval.phase)" type="button" class="link" @click="$emit('dismiss', approval.id)">Dismiss</button>
      </p>
    </div>
  </div>
</template>

<style scoped>
.approval {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin-bottom: 20px;
  padding: 14px 16px;
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  background: var(--surface);
  font-size: 15px;
}
.approval.approved {
  background: var(--success-soft);
}
.approval > div {
  flex: 1 1 260px;
}
.title {
  font-weight: 600;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 18px;
}
</style>
