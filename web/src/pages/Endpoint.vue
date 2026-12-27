<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { call, get, message, post, type Endpoint, type Receipt, type ReceiverMode } from '../api'
import { fullTime, kinds, modes, ms, num, percent, span, time } from '../format'
import { useLive, useNow } from '../live'
import CopyLine from '../parts/CopyLine.vue'
import EndpointForm from '../parts/EndpointForm.vue'
import EndpointState from '../parts/EndpointState.vue'
import Modal from '../parts/Modal.vue'
import Sticker from '../parts/Sticker.vue'
import { can, session } from '../session'

const props = defineProps<{ id: string }>()
const app = session.appId
const router = useRouter()
const path = computed(() => `/apps/${app}/endpoints/${encodeURIComponent(props.id)}`)
const { data, error, reload } = useLive(async () => {
  const e = await get<Endpoint>(path.value)
  return { e, receipts: e.receiver ? await get<Receipt[]>(`${path.value}/receipts`) : [] }
}, () => props.id)
const now = useNow()
const failure = ref('')
const info = ref('')
const busy = ref(false)
const editing = ref(false)
const deleting = ref(false)
const secret = ref('')

async function act(run: () => Promise<unknown>, ok = '') {
  busy.value = true
  failure.value = info.value = ''
  try {
    await run()
    info.value = ok
  } catch (e) {
    failure.value = message(e)
  }
  busy.value = false
  await reload()
}
const setMode = (mode: string) => act(() => call('PUT', `${path.value}/receiver`, { mode }))
const activate = () => act(() => post(`${path.value}/activate`), 'Tujuan aktif. Kiriman yang menunggu langsung diproses.')
const chat = computed(() => (data.value && data.value.e.kind !== 'webhook' ? kinds[data.value.e.kind] : ''))
const pause = () => act(() => post(`${path.value}/pause`))
const show = () => act(async () => (secret.value = (await get<{ secret: string }>(`${path.value}/secret`)).secret))
const rotate = () => act(async () => {
  await post(`${path.value}/secret`)
  secret.value = (await get<{ secret: string }>(`${path.value}/secret`)).secret
}, 'Rahasia diganti. Selama 24 jam pesan ditandatangani dengan rahasia baru dan lama.')
const redeliver = () => act(async () => {
  const { count } = await post<{ count: number }>(`${path.value}/redeliver`, { since: '1970-01-01T00:00:00Z' })
  return count
}, 'Kiriman yang gagal dimasukkan lagi ke antrean.')
async function remove() {
  await act(() => call('DELETE', path.value))
  if (!failure.value) await router.push(`/a/${app}/tujuan`)
  deleting.value = false
}
const holdLeft = computed(() => (data.value?.e.hold_until ? (Date.parse(data.value.e.hold_until) - now.value) / 1000 : 0))
const pauseLeft = computed(() => (data.value?.e.open_until ? (Date.parse(data.value.e.open_until) - now.value) / 1000 : 0))
</script>
<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="data">
    <RouterLink :to="`/a/${app}/tujuan`">Semua tujuan</RouterLink>
    <div class="row apart head">
      <div class="row"><h1>{{ data.e.description }}</h1><EndpointState :e="data.e" /></div>
      <div v-if="can('pengembang')" class="row">
        <button v-if="data.e.status === 'aktif'" :disabled="busy" @click="pause">Jeda</button>
        <button v-else-if="data.e.status === 'jeda'" class="main" :disabled="busy" @click="activate">Lanjutkan</button>
        <button @click="editing = true">Ubah</button>
      </div>
    </div>
    <p v-if="failure" class="error gap" role="alert">{{ failure }}</p>
    <p v-if="info" class="ok gap" role="status">{{ info }}</p>

    <section v-if="data.e.status === 'belum' && chat" class="note gap stack">
      <h2>{{ chat }} menolak aksesnya</h2>
      <p>{{ chat === 'Discord' ? 'Webhook-nya dihapus atau tokennya diganti.' : 'Botnya dikeluarkan, diblokir, atau tokennya diganti.' }} {{ num(data.e.waiting) }} pesan menunggu dan dikirim begitu tersambung lagi.</p>
      <div v-if="can('pengembang')" class="row"><button class="main" @click="editing = true">Sambungkan lagi</button><button :disabled="busy" @click="activate">Coba akses lama</button></div>
    </section>
    <section v-else-if="data.e.status === 'belum'" class="note gap stack">
      <h2>Verifikasi alamat ini</h2>
      <p>Pasang rahasia di bawah ke servermu, lalu jalankan pemeriksaan. Sampai mengirim tantangan yang hanya bisa dijawab oleh pemegang rahasianya. <RouterLink to="/panduan#verifikasi">Cara menjawabnya</RouterLink></p>
      <button v-if="can('pengembang')" class="main" :disabled="busy" @click="activate">{{ busy ? 'Memeriksa…' : 'Periksa sekarang' }}</button>
    </section>
    <section v-else-if="data.e.status === 'mati'" class="note gap stack">
      <p>{{ data.e.status_reason === '410' ? 'Servernya menjawab 410 Gone, jadi kiriman dihentikan.' : 'Tidak ada satu pun kiriman yang diterima selama masa coba, jadi kiriman dihentikan.' }}</p>
      <button v-if="can('pengembang')" class="main" :disabled="busy" @click="activate">Periksa dan aktifkan lagi</button>
    </section>
    <section v-else-if="data.e.open_until && pauseLeft > 0" class="label pad gap held">
      <h2 class="num">Ditahan {{ span(pauseLeft) }} lagi</h2>
      <p>Gagal {{ num(data.e.failures) }} kali beruntun. Setelah jeda ini satu pesan dikirim untuk memeriksa tujuannya. Kalau diterima, {{ num(data.e.waiting) }} kiriman yang menunggu dilanjutkan.</p>
      <button v-if="can('pengembang')" class="small" :disabled="busy" @click="activate">Coba sekarang</button>
    </section>

    <section v-if="data.e.receiver" class="label gap">
      <div class="pad">
        <h2>Perilaku penerima uji</h2>
        <div class="modes" role="radiogroup" aria-label="Perilaku penerima uji">
          <label v-for="([t], k) in modes" :key="k" :class="{ on: data.e.receiver === k }"><input type="radio" name="mode" :value="k" :checked="data.e.receiver === k" :disabled="!can('pengembang')" @change="setMode(k)" />{{ t }}</label>
        </div>
        <p>{{ modes[data.e.receiver as ReceiverMode][1] }}</p>
      </div>
      <div class="scroll">
        <table v-if="data.receipts.length">
          <thead><tr><th>Diterima penerima</th><th>Pesan</th><th>Tanda tangan</th><th>Dijawab</th></tr></thead>
          <tbody><tr v-for="r in data.receipts.slice(0, 12)" :key="r.id">
            <td class="num nowrap">{{ time(r.at) }}</td>
            <td><RouterLink :to="`/a/${app}/pesan/${r.webhook_id}`">{{ r.event_type }}</RouterLink> <Sticker v-if="r.repeat" kind="awas">Berulang</Sticker></td>
            <td>{{ r.signature_ok ? 'Cocok' : 'Tidak cocok' }}</td>
            <td class="num">{{ r.responded }}</td>
          </tr></tbody>
        </table>
      </div>
    </section>

    <section class="label gap facts">
      <dl>
        <div v-if="chat"><dt>{{ chat }}</dt><dd class="wrap">{{ data.e.place || data.e.url }}</dd></div>
        <div v-else><dt>Alamat</dt><dd class="wrap">{{ data.e.url }}</dd></div>
        <div><dt>Jenis pesan</dt><dd class="wrap">{{ data.e.event_types.join(', ') || 'Semua' }}</dd></div>
        <div v-if="chat"><dt>Kecepatan</dt><dd class="num">Satu per satu, mengikuti batas {{ chat }}<template v-if="holdLeft > 0">. Berikutnya dalam {{ span(holdLeft) }}</template></dd></div>
        <div v-else><dt>Kiriman bersamaan</dt><dd class="num">Paling banyak {{ data.e.max_concurrency }}</dd></div>
        <div><dt>24 jam terakhir</dt><dd class="num">{{ data.e.attempts ? `${num(data.e.succeeded)} dari ${num(data.e.attempts)} percobaan diterima (${percent(data.e.succeeded, data.e.attempts)})` : 'Belum ada percobaan' }}<template v-if="data.e.p95 !== null">, 95% dijawab dalam {{ ms(data.e.p95) }}</template></dd></div>
        <div><dt>Antrean</dt><dd class="num">{{ num(data.e.waiting) }} menunggu, {{ num(data.e.failed) }} gagal
          <button v-if="data.e.failed && data.e.status !== 'mati' && can('pengembang')" class="small" :disabled="busy" @click="redeliver">Kirim ulang yang gagal</button></dd></div>
      </dl>
    </section>

    <section v-if="can('pengembang') && !chat" class="label pad gap stack">
      <h2>Rahasia penandatanganan</h2>
      <p class="soft">Dipakai servermu untuk memastikan pesan benar dari Sampai. Setiap kali dilihat, tercatat di riwayat tim.</p>
      <CopyLine v-if="secret" :value="secret" label="rahasia" />
      <p v-if="data.e.old_secret_until">Rahasia lama masih ikut dipakai sampai {{ fullTime(data.e.old_secret_until) }}.</p>
      <div class="row">
        <button v-if="!secret" class="small" :disabled="busy" @click="show">Lihat rahasia</button>
        <button class="small" :disabled="busy" @click="rotate">Ganti rahasia</button>
      </div>
    </section>

    <p v-if="can('pengembang')" class="gap"><button class="danger small" @click="deleting = true">Hapus tujuan</button></p>

    <EndpointForm v-if="editing" :app="app" :endpoint="data.e" @close="editing = false" @saved="editing = false; reload()" />
    <Modal v-if="deleting" title="Hapus tujuan ini?" @close="deleting = false">
      <p>Semua kiriman dan catatan percobaan ke {{ data.e.description }} ikut terhapus dan tidak bisa dikembalikan.</p>
      <button class="danger del" :disabled="busy" @click="remove">Hapus</button>
    </Modal>
  </template>
</template>
<style scoped>
.head { margin: 10px 0 20px; }
h1 { overflow-wrap: anywhere; }
.gap { margin-bottom: 18px; }
.ok { border: 2px solid var(--ok); border-radius: 5px; background: #e6f4ed; padding: 9px 13px; }
.held { border-left: 10px solid var(--bad); display: grid; gap: 8px; justify-items: start; }
.modes { display: flex; flex-wrap: wrap; margin: 12px 0 10px; border: 2px solid var(--ink); border-radius: 5px; overflow: hidden; width: fit-content; max-width: 100%; }
.modes label { margin: 0; padding: 7px 17px; cursor: pointer; position: relative; }
.modes label + label { border-left: 2px solid var(--ink); }
.modes .on { background: var(--ink); color: #fff; }
.modes input { position: absolute; inset: 0; opacity: 0; margin: 0; cursor: pointer; }
.modes label:focus-within { outline: 3px solid #2a62ff; outline-offset: -3px; }
table { border-top: 2px solid var(--ink); }
.nowrap { white-space: nowrap; }
dl > div { display: grid; grid-template-columns: 190px 1fr; gap: 4px 16px; padding: 10px 20px; }
dl > div + div { border-top: 1px solid var(--line); }
dt { color: var(--soft); }
dd button { margin-left: 8px; }
.del { margin-top: 18px; }
@media (max-width: 640px) {
  dl > div { grid-template-columns: 1fr; padding: 9px 14px; }
  .modes { width: 100%; }
  .modes label { flex: 1 1 auto; text-align: center; padding: 8px 9px; font-size: .92rem; }
}
</style>
