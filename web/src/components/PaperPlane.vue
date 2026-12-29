<script setup lang="ts">
defineProps<{ small: boolean; busy: boolean }>()
</script>

<template>
  <svg class="plane" :class="{ small, busy }" viewBox="0 0 690 250" fill="none" aria-hidden="true" focusable="false">
    <defs>
      <linearGradient id="plane-left" x1="370" y1="104" x2="560" y2="60" gradientUnits="userSpaceOnUse">
        <stop stop-color="#FF9B38" />
        <stop offset="1" stop-color="#FF6A12" />
      </linearGradient>
      <linearGradient id="plane-right" x1="540" y1="90" x2="640" y2="200" gradientUnits="userSpaceOnUse">
        <stop stop-color="#FF7427" />
        <stop offset="1" stop-color="#F04404" />
      </linearGradient>
    </defs>
    <path
      class="trail"
      d="M12 202c38 30 82 44 128 42 46-2 82-20 82-52 0-18-10-30-22-30s-21 13-21 29c0 30 38 46 82 45 72-1 140-42 195-82"
      stroke="#E8895A"
      stroke-width="3"
      stroke-linecap="round"
      stroke-dasharray="9 10"
    />
    <g class="body">
      <path d="M678 12 370 113l108 31L678 12Z" fill="url(#plane-left)" />
      <path d="M678 12 478 144l22 69 15-67L678 12Z" fill="#C33F08" />
      <path d="m515 146 39 20-54 47 15-67Z" fill="#FF8D4D" />
      <path d="M678 12 515 146l110 54L678 12Z" fill="url(#plane-right)" />
      <path d="M678 12 370 113M678 12 515 146" stroke="#FFC79A" stroke-width="1.5" stroke-linecap="round" />
    </g>
  </svg>
</template>

<style scoped>
.plane {
  position: absolute;
  top: 60px;
  right: 88px;
  z-index: -1;
  width: 460px;
  overflow: visible;
  pointer-events: none;
  transform-origin: 100% 0;
  transition: transform var(--slow) var(--ease);
}
.plane.small {
  transform: translate(12px, -34px) scale(0.62);
}
.busy .trail {
  animation: fly 0.9s linear infinite;
}
@keyframes fly {
  to {
    stroke-dashoffset: -38;
  }
}

/* The heading needs the room before the illustration does. */
@media (max-width: 1160px) {
  .plane {
    top: 44px;
    width: 340px;
  }
  .plane.small {
    transform: translate(8px, -20px) scale(0.72);
  }
}
@media (max-width: 900px) {
  .plane {
    top: 32px;
    right: 28px;
    width: 230px;
  }
  .plane.small {
    transform: translate(4px, -12px) scale(0.8);
  }
}
@media (max-width: 600px) {
  .plane {
    top: 20px;
    right: 18px;
    width: 150px;
  }
}
</style>
