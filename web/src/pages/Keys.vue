<script setup lang="ts">
import { computed, ref } from 'vue'
import { call, get, message, post, type ApiKey } from '../api'
import { fullTime, time } from '../format'
import { useLive } from '../live'
import CopyLine from '../parts/CopyLine.vue'
import { can, session } from '../session'

const app = session.appId
const { data, error, reload } = useLive(() => get<ApiKey[]>(`/apps/${app}/keys`))
const name = ref('')
const token = ref('')
const failure = ref('')
const origin = location.origin
const curl = computed(() => `curl -X POST ${origin}/v1/messages \\
  -H "Authorization: Bearer ${token.value || 'smp_…'}" \\
  -H "Content-Type: application/json" \\
  -H "Idempotency-Key: pesanan-1046-dibuat" \\
  -d '{"type":"pesanan.dibuat","data":{"pesanan":"TK-1046","total":98000}}'`)

async function create() {
  failure.value = ''
  try {
    token.value = (await post<{ token: string }>(`/apps/${app}/keys`, { name: name.value })).token
    name.value = ''
  } catch (e) {
    failure.value = message(e)
  }
  void reload()
}
async function revoke(k: ApiKey) {
  if (!confirm(`Cabut kunci "${k.name}"? Server yang memakainya langsung tidak bisa mengirim pesan.`)) return
  try {
    await call('DELETE', `/apps/${app}/keys/${k.id}`)
  } catch (e) {
    failure.value = message(e)
  }
  void reload()
}
</script>
<template>
  <h1>Kunci API</h1>
  <p v-if="error || failure" class="error gap" role="alert">{{ error || failure }}</p>
  <section v-if="token" class="note gap stack">
    <p><b>Salin kunci ini sekarang.</b> Sampai hanya menyimpan sidiknya, jadi kunci ini tidak bisa ditampilkan lagi.</p>
    <CopyLine :value="token" label="kunci API" />
  </section>
  <form v-if="can('pengelola')" class="label pad gap add" @submit.prevent="create">
    <label>Nama kunci<input v-model="name" required maxlength="80" placeholder="Server produksi" /></label>
    <button class="main">Buat kunci</button>
  </form>
  <div v-if="data" class="label gap scroll">
    <table v-if="data.length">
      <thead><tr><th>Nama</th><th>Kunci</th><th>Dibuat</th><th>Terakhir dipakai</th><th /></tr></thead>
      <tbody><tr v-for="k in data" :key="k.id">
        <td class="wrap"><b>{{ k.name }}</b></td><td><code>smp_…{{ k.hint }}</code></td>
        <td class="num" :title="fullTime(k.created_at)">{{ time(k.created_at) }}</td><td class="num">{{ k.last_used_at ? time(k.last_used_at) : 'Belum pernah' }}</td>
        <td class="end"><button v-if="can('pengelola')" class="small danger" @click="revoke(k)">Cabut</button></td>
      </tr></tbody>
    </table>
    <p v-else class="empty">Belum ada kunci.</p>
  </div>
  <h2>Mengirim pesan dari servermu</h2>
  <pre class="code">{{ curl }}</pre>
  <p class="soft after">Kirim ulang dengan Idempotency-Key yang sama kalau jawabannya tidak sampai. Pesannya tidak akan tercatat dua kali. <RouterLink to="/panduan">Panduan lengkap</RouterLink></p>
</template>
<style scoped>
h1 { margin-bottom: 18px; }
.gap { margin-bottom: 18px; }
.add { display: flex; gap: 12px; align-items: end; }
.add label { flex: 1; margin: 0; }
h2 { margin: 30px 0 10px; }
.after { margin-top: 10px; }
.end { text-align: right; }
@media (max-width: 480px) { .add { display: grid; } }
</style>
