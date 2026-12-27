<script setup lang="ts">
import type { Endpoint } from '../api'
import Sticker from './Sticker.vue'

defineProps<{ e: Pick<Endpoint, 'kind' | 'status' | 'open_until' | 'failures'> }>()
</script>
<template>
  <Sticker v-if="e.status === 'mati'" kind="gagal">Dimatikan</Sticker>
  <Sticker v-else-if="e.status === 'belum'" kind="awas">{{ e.kind === 'webhook' ? 'Belum diverifikasi' : 'Akses ditolak' }}</Sticker>
  <Sticker v-else-if="e.status === 'jeda'" kind="menunggu">Dijeda</Sticker>
  <Sticker v-else-if="e.open_until" kind="gagal">Ditahan sementara</Sticker>
  <Sticker v-else-if="e.failures > 0" kind="awas">{{ e.failures }} gagal beruntun</Sticker>
  <Sticker v-else kind="sampai">Lancar</Sticker>
</template>
