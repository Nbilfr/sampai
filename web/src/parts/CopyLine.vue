<script setup lang="ts">
import { ref } from 'vue'

const props = defineProps<{ value: string; label?: string }>()
const copied = ref(false)
async function copy() {
  try {
    await navigator.clipboard.writeText(props.value)
    copied.value = true
    setTimeout(() => (copied.value = false), 1600)
  } catch {
    /* The text stays selectable. */
  }
}
</script>
<template>
  <div class="copy">
    <code>{{ value }}</code>
    <button class="small" :aria-label="`Salin ${label ?? ''}`" @click="copy">{{ copied ? 'Tersalin' : 'Salin' }}</button>
  </div>
</template>
<style scoped>
.copy { display: flex; align-items: center; gap: 10px; border: 1.5px solid var(--ink); border-radius: 4px; padding: 6px 6px 6px 12px; background: #f3f4f7; }
code { flex: 1; min-width: 0; overflow-wrap: anywhere; user-select: all; }
</style>
