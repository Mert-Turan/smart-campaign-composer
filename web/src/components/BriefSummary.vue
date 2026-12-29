<script setup lang="ts">
import { computed, ref } from 'vue'
import type { AudiencePreview } from '../lib/audienceApi.ts'
import { MAX_BRIEF_LENGTH, briefLength } from '../lib/brief.ts'
import AppIcon from './AppIcon.vue'
import ChannelList from './ChannelList.vue'
import ConfirmStrip from './ConfirmStrip.vue'

const props = defineProps<{ brief: string; preview: AudiencePreview; losesEdits: boolean }>()
const emit = defineEmits<{ edit: [] }>()
const confirming = ref(false)
function edit() {
  if (props.losesEdits) confirming.value = true
  else emit('edit')
}
const count = computed(() => briefLength(props.brief).toLocaleString('en-US'))
</script>

<template>
  <div class="panel">
    <h2><AppIcon name="lines" />Campaign brief</h2>
    <div class="brief">
      <p class="text" tabindex="0" role="region" aria-label="Your brief">{{ brief }}</p>
      <p class="count">{{ count }} / {{ MAX_BRIEF_LENGTH.toLocaleString('en-US') }}<span class="visually-hidden"> characters</span></p>
    </div>
    <dl>
      <div>
        <dt>Channels</dt>
        <dd><ChannelList /></dd>
      </div>
      <div>
        <dt>Offer</dt>
        <!-- The number is printed as received: no rounding and no locale formatting. -->
        <dd class="offer"><AppIcon name="tag" />{{ preview.offer.percent }}% discount</dd>
      </div>
      <div v-if="preview.content_preferences.length">
        <dt>Content preferences</dt>
        <dd class="preferences">
          <span v-for="(preference, index) in preview.content_preferences" :key="index">{{ preference }}</span>
        </dd>
      </div>
    </dl>
    <ConfirmStrip
      v-if="confirming"
      question="Editing the brief discards your edited messages."
      keep="Keep them"
      confirm="Edit brief anyway"
      @keep="confirming = false"
      @confirm="$emit('edit')"
    />
    <button v-else type="button" class="button secondary" @click="edit"><AppIcon name="pencil" />Edit brief</button>
  </div>
</template>

<style scoped>
.brief {
  border: 1px solid var(--border);
  border-radius: 16px;
  background: #fbfaf8;
}
.text {
  max-height: 400px;
  padding: 16px 20px 0;
  overflow: auto;
  border-radius: 16px;
  font-size: 18px;
  line-height: 1.66;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.count {
  padding: 10px 18px 14px;
  color: var(--muted);
  font-size: 14px;
  text-align: right;
}
dl {
  margin: 8px 0 20px;
}
dl > div {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px 24px;
  min-height: 34px;
  padding: 11px 0;
}
dl > div:first-child {
  border-bottom: 1px solid var(--border);
}
dt {
  color: var(--muted);
}
dd {
  margin: 0;
}
.offer {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 16px 5px 12px;
  border-radius: 8px;
  background: var(--accent-soft);
  color: var(--primary-dark);
  font-weight: 600;
}
.offer .icon {
  width: 18px;
}
.preferences {
  display: grid;
  gap: 4px;
  font-weight: 600;
  text-align: right;
  overflow-wrap: anywhere;
}
</style>
