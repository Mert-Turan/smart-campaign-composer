<script setup lang="ts">
import AppIcon from './AppIcon.vue'

const steps = ['Audience', 'Content', 'Review & send']
const available = 2 // approval and sending come later
defineProps<{ current: number }>()
</script>

<template>
  <header class="header">
    <p class="brand">
      <img src="/favicon.svg" alt="" width="40" height="40" />
      Smart Campaign Composer
    </p>
    <ol class="steps" aria-label="Campaign steps">
      <li v-for="(step, index) in steps" :key="step" :aria-current="index === current ? 'step' : undefined" :class="{ done: index < current }">
        <span class="number" aria-hidden="true">{{ index + 1 }}</span>
        {{ step }}
        <span v-if="index >= available" class="visually-hidden">(not available yet)</span>
        <span v-else-if="index < current" class="visually-hidden">(done)</span>
      </li>
    </ol>
    <p class="mode"><AppIcon name="flask" />Mock mode</p>
  </header>
</template>

<style scoped>
.header {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 12px 24px;
  box-sizing: border-box;
  min-height: 85px;
  padding: 12px 64px 12px 56px;
  background: var(--surface);
  border-bottom: 1px solid var(--border);
}
.brand {
  display: flex;
  align-items: center;
  gap: 12px;
  font-size: 21px;
  font-weight: 600;
  letter-spacing: -0.02em;
  white-space: nowrap;
}
.steps {
  display: flex;
  margin: 0;
  padding: 0;
  list-style: none;
  color: var(--muted);
}
.steps li {
  display: flex;
  align-items: center;
  gap: 10px;
  white-space: nowrap;
}
.steps li + li::before {
  content: '';
  width: 48px;
  height: 1px;
  margin: 0 6px 0 16px;
  background: var(--border-strong);
}
.number {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 50%;
  background: #f1efe9;
  font-size: 14px;
  font-weight: 600;
}
[aria-current] {
  color: var(--text);
  font-weight: 600;
}
[aria-current] .number {
  background: var(--primary);
  color: #fff;
}
.done .number {
  background: var(--accent-soft);
  color: var(--primary-dark);
}
.mode {
  display: flex;
  align-items: center;
  justify-self: end;
  gap: 8px;
  color: var(--muted);
  font-size: 15px;
  white-space: nowrap;
}

@media (max-width: 1160px) {
  .header {
    grid-template-columns: 1fr auto;
    padding: 14px var(--gutter);
  }
  .steps {
    grid-row: 2;
    grid-column: 1 / -1;
  }
}
@media (max-width: 600px) {
  .header {
    gap: 14px 8px;
  }
  .brand {
    gap: 8px;
    font-size: 16px;
  }
  .brand img {
    width: 28px;
    height: 28px;
  }
  .mode {
    gap: 5px;
    font-size: 13px;
  }
  .steps {
    justify-content: space-between;
    font-size: 14px;
  }
  .steps li {
    gap: 6px;
  }
  .steps li + li::before {
    display: none;
  }
  .number {
    width: 22px;
    height: 22px;
    font-size: 12px;
  }
}
@media (max-width: 350px) {
  .brand {
    font-size: 14px;
    line-height: 1.2;
    white-space: normal;
  }
  .steps {
    font-size: 12.5px;
    letter-spacing: -0.02em;
  }
  .steps li {
    gap: 4px;
  }
  .number {
    width: 20px;
    height: 20px;
  }
}
</style>
