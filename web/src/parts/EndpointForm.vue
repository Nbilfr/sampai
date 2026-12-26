<script setup lang="ts">
import { ref } from 'vue'
import { call, message, type Endpoint, type ReceiverMode } from '../api'
import { modes } from '../format'
import { team } from '../session'
import Modal from './Modal.vue'

const props = defineProps<{ app: string; endpoint?: Endpoint }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const e = props.endpoint
const guest = !!team.value?.expires_at
const builtin = ref(e ? e.receiver !== null : guest)
const mode = ref<ReceiverMode>('terima')
const url = ref(e?.url ?? '')
const description = ref(e?.description ?? '')
const types = ref(e?.event_types.join('\n') ?? '')
const concurrency = ref(e?.max_concurrency ?? 5)
const error = ref('')
const busy = ref(false)

async function save() {
  busy.value = true
  error.value = ''
  const body = {
    url: url.value.trim(), description: description.value, event_types: types.value.split(/[\s,]+/).filter(Boolean),
    max_concurrency: concurrency.value, receiver: !e && builtin.value ? mode.value : '',
  }
  try {
    const path = `/apps/${props.app}/endpoints`
    if (e) await call('PATCH', `${path}/${e.id}`, body)
    emit('saved', e ? e.id : (await call<{ id: string }>('POST', path, body)).id)
  } catch (x) {
    error.value = message(x)
  }
  busy.value = false
}
</script>
<template>
  <Modal :title="e ? 'Ubah tujuan' : 'Tujuan baru'" @close="emit('close')">
    <form @submit.prevent="save">
      <label>Nama<input v-model="description" autofocus required maxlength="80" placeholder="Pembukuan" /></label>
      <fieldset v-if="!e">
        <legend>Kirim ke mana?</legend>
        <label class="radio"><input v-model="builtin" type="radio" :value="false" :disabled="guest" />Server sendiri<small v-if="guest">Perlu akun.</small></label>
        <label class="radio"><input v-model="builtin" type="radio" :value="true" />Penerima uji bawaan<small>Bisa diatur supaya gagal, lambat, atau sibuk.</small></label>
      </fieldset>
      <label v-if="!builtin">Alamat<input v-model="url" type="url" required placeholder="https://contoh.id/webhook" spellcheck="false" />
        <small v-if="e">Kalau alamatnya berubah, kiriman ditahan sampai alamat baru diverifikasi.</small></label>
      <label v-else-if="!e">Perilaku<select v-model="mode"><option v-for="([t, d], k) in modes" :key="k" :value="k">{{ t }}: {{ d }}</option></select></label>
      <label>Jenis pesan<textarea v-model="types" class="types" spellcheck="false" placeholder="pembayaran.*&#10;pesanan.dibuat" />
        <small>Satu per baris. Kosongkan untuk menerima semuanya.</small></label>
      <label>Kiriman bersamaan<input v-model.number="concurrency" type="number" min="1" max="50" required /></label>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="main go" :disabled="busy">Simpan</button>
    </form>
  </Modal>
</template>
<style scoped>
.types { min-height: 74px; }
.go { margin-top: 6px; }
.error { margin-bottom: 12px; }
fieldset { border: 0; padding: 0; margin: 0 0 14px; }
legend { font-weight: 600; padding: 0 0 6px; }
.radio { display: grid; grid-template-columns: 20px 1fr; column-gap: 8px; font-weight: 500; margin-bottom: 6px; align-items: center; }
.radio input { width: 18px; height: 18px; margin: 0; accent-color: var(--ink); }
.radio small { grid-column: 2; }
</style>
