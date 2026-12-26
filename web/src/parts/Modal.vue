<script setup lang="ts">
import { onMounted, useId, useTemplateRef } from 'vue'

defineProps<{ title: string }>()
const emit = defineEmits<{ close: [] }>()
const box = useTemplateRef<HTMLDialogElement>('box')
const id = useId()
onMounted(() => box.value?.showModal())
</script>
<template>
  <Teleport to="body">
    <dialog ref="box" :aria-labelledby="id" @close="emit('close')" @mousedown.self="box?.close()">
      <div class="in">
        <header><h2 :id="id">{{ title }}</h2><button class="plain" aria-label="Tutup" @click="box?.close()">Tutup</button></header>
        <slot />
      </div>
    </dialog>
  </Teleport>
</template>
<style scoped>
dialog { width: min(560px, calc(100vw - 24px)); max-height: calc(100dvh - 24px); padding: 0; border: 2px solid var(--ink); border-radius: 6px; background: var(--paper); color: inherit; }
dialog::backdrop { background: #15171c99; }
.in { padding: 20px 22px 24px; }
header { display: flex; justify-content: space-between; align-items: baseline; gap: 16px; margin-bottom: 14px; }
h2 { font-size: 1.45rem; }
</style>
