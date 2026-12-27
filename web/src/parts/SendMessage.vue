<script setup lang="ts">
import { ref } from 'vue'
import { message, post } from '../api'
import Modal from './Modal.vue'

const props = defineProps<{ app: string; types: string[] }>()
const emit = defineEmits<{ close: []; sent: [id: string] }>()
const kind = ref(props.types.find((t) => !t.startsWith('github.')) ?? 'catatan.baru')
const data = ref('{\n  "isi": ""\n}')
const count = ref(1)
const error = ref('')
const busy = ref(false)

async function send() {
  error.value = ''
  let parsed: unknown
  try {
    parsed = JSON.parse(data.value)
  } catch (e) {
    error.value = 'Data bukan JSON yang sah: ' + message(e)
    return
  }
  busy.value = true
  try {
    let id = ''
    for (let i = 0; i < count.value; i++) id = (await post<{ id: string }>(`/apps/${props.app}/messages`, { type: kind.value.trim(), data: parsed })).id
    emit('sent', count.value === 1 ? id : '')
  } catch (e) {
    error.value = message(e)
  }
  busy.value = false
}
</script>
<template>
  <Modal title="Kirim pesan" @close="emit('close')">
    <form @submit.prevent="send">
      <label>Jenis pesan<input v-model="kind" autofocus list="jenis" required maxlength="128" autocapitalize="off" spellcheck="false" />
        <datalist id="jenis"><option v-for="t in types" :key="t" :value="t" /></datalist></label>
      <label>Data (JSON)<textarea v-model="data" spellcheck="false" /></label>
      <label>Jumlah<select v-model.number="count"><option :value="1">1 pesan</option><option :value="20">20 pesan</option></select></label>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="main go" :disabled="busy">{{ busy ? 'Mengirim…' : 'Kirim' }}</button>
    </form>
  </Modal>
</template>
<style scoped>.go { margin-top: 14px; }</style>
