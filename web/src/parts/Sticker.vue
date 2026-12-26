<script setup lang="ts">
defineProps<{ kind: 'sampai' | 'gagal' | 'menunggu' | 'mengirim' | 'batal' | 'awas' }>()
</script>
<template><span class="sticker" :class="kind"><slot /></span></template>
<style scoped>
.sticker { display: inline-block; padding: .12em .5em .1em; border: 1.5px solid var(--ink); border-radius: 3px; font-stretch: 84%; font-weight: 700; font-size: .84rem; line-height: 1.35; white-space: nowrap; background: var(--paper); }
.sampai { background: var(--ok); border-color: var(--ok); color: #fff; }
.gagal { background: var(--bad); border-color: var(--bad); color: #fff; }
.awas { background: var(--warn); }
.menunggu, .mengirim { border-style: dashed; }
.batal { color: var(--soft); border-color: var(--line); }
</style>
