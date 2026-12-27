<script setup lang="ts">
import { computed, ref } from 'vue'
import { get, message, post, type Delivery, type Endpoint, type MessageDetail } from '../api'
import { errors, fullTime, ms, span, statusText, time, where } from '../format'
import { useLive, useNow } from '../live'
import AttemptStrip from '../parts/AttemptStrip.vue'
import Sticker from '../parts/Sticker.vue'
import { attemptTimes, upcoming } from '../schedule'
import { can, session } from '../session'

const props = defineProps<{ id: string }>()
const app = session.appId
const { data, error, reload } = useLive(
  () => Promise.all([get<MessageDetail>(`/apps/${app}/messages/${encodeURIComponent(props.id)}`), get<Endpoint[]>(`/apps/${app}/endpoints`)]),
  () => props.id,
)
const now = useNow()
const failure = ref('')
const names = computed(() => new Map(data.value?.[1].map((e) => [e.id, e.description])))

const strips = computed(() => {
  const m = data.value?.[0]
  if (!m) return []
  const start = Date.parse(m.created_at)
  const at = (iso: string) => Math.max(0, (Date.parse(iso) - start) / 1000)
  return m.deliveries.map((d) => {
    const attempts = d.log.map((a) => ({ at: at(a.started_at), ok: a.ok }))
    const planned = d.status === 'menunggu' ? upcoming(m.schedule, d.step, Math.max(at(d.next_at), d.open_until ? at(d.open_until) : 0, d.hold_until ? at(d.hold_until) : 0)) : []
    const end = Math.max(attemptTimes(m.schedule).at(-1)! * 1.15, (attempts.at(-1)?.at ?? 0) * 1.05, planned.at(-1) ?? 0)
    return { d, attempts, planned, end }
  })
})

function waiting(d: Delivery): string {
  if (d.endpoint_status === 'belum') return d.kind === 'webhook' ? 'Menunggu alamat tujuannya diverifikasi.' : 'Aksesnya ditolak. Menunggu tujuannya disambungkan lagi.'
  if (d.endpoint_status === 'jeda') return 'Menunggu tujuannya dilanjutkan.'
  if (d.endpoint_status === 'mati') return 'Tujuannya dimatikan. Aktifkan lagi untuk melanjutkan.'
  const next = (Date.parse(d.next_at) - now.value) / 1000
  const open = d.open_until ? (Date.parse(d.open_until) - now.value) / 1000 : 0
  if (open > 0 && open >= next) return `Tujuan ini ditahan sementara karena gagal beruntun. Diperiksa lagi dalam ${span(open)}.`
  const hold = d.hold_until ? (Date.parse(d.hold_until) - now.value) / 1000 : 0
  if (hold > 0 && hold >= next) return `Mengikuti batas kecepatan. Dikirim dalam ${span(hold)}.`
  return next > 0 ? `Percobaan berikutnya dalam ${span(next)}.` : 'Segera dikirim.'
}
async function act(d: Delivery, what: 'redeliver' | 'cancel') {
  failure.value = ''
  try {
    await post(`/apps/${app}/deliveries/${d.id}/${what}`)
  } catch (e) {
    failure.value = message(e)
  }
  void reload()
}
</script>
<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="data">
    <RouterLink :to="`/a/${app}/pesan`">Semua pesan</RouterLink>
    <h1>{{ data[0].title || data[0].type }}</h1>
    <p class="soft wrap meta"><b v-if="data[0].title">{{ data[0].type }}</b> <code>{{ data[0].id }}</code> <span>{{ fullTime(data[0].created_at) }}</span></p>
    <p v-if="failure" class="error" role="alert">{{ failure }}</p>

    <article v-for="{ d, attempts, planned, end } in strips" :key="d.id" class="label resi">
      <header>
        <div class="to"><RouterLink :to="`/a/${app}/tujuan/${d.endpoint}`">{{ names.get(d.endpoint) }}</RouterLink><span class="soft wrap">{{ where(d) }}</span></div>
        <div class="state"><Sticker :kind="d.status">{{ statusText[d.status] }}</Sticker>
          <span v-if="d.status === 'sampai' && d.finished_at" class="num">{{ d.log.length === 1 ? 'Sekali kirim' : `${span((Date.parse(d.finished_at) - Date.parse(data[0].created_at)) / 1000)} setelah dibuat` }}</span></div>
      </header>
      <div class="pad">
        <AttemptStrip :attempts="attempts" :planned="planned" :end="end" :now="d.status === 'menunggu' ? (now - Date.parse(data[0].created_at)) / 1000 : undefined" />
        <div class="row apart after">
          <p class="num">
            <template v-if="d.status === 'menunggu'">{{ waiting(d) }}</template>
            <template v-else-if="d.status === 'mengirim'">Sedang dikirim.</template>
            <template v-else-if="d.status === 'gagal'">{{ d.kind !== 'webhook' && d.log.length === 1 ? 'Pesan ini ditolak, jadi tidak diulang.' : 'Semua percobaan habis. Kirim ulang setelah tujuannya diperbaiki.' }}</template>
            <template v-else-if="d.status === 'batal'">Dibatalkan.</template>
          </p>
          <span v-if="can('pengembang')" class="row">
            <button v-if="d.status === 'menunggu'" class="small" @click="act(d, 'cancel')">Batalkan</button>
            <button v-if="d.status !== 'mengirim' && d.endpoint_status !== 'mati'" class="small" @click="act(d, 'redeliver')">{{ d.status === 'menunggu' ? 'Kirim sekarang' : 'Kirim ulang' }}</button>
          </span>
        </div>
        <ol v-if="d.log.length">
          <li v-for="(a, i) in d.log" :key="i">
            <span class="num soft">{{ a.number }}</span>
            <span class="num">{{ time(a.started_at) }}</span>
            <b :class="a.ok ? 'good' : 'bad'">{{ a.status_code ?? errors[a.error] ?? a.error }}</b>
            <span class="num soft">{{ a.duration_ms ? ms(a.duration_ms) : '' }}</span>
            <code v-if="a.response" class="wrap">{{ a.response }}</code>
          </li>
        </ol>
      </div>
    </article>
    <p v-if="strips.length === 0" class="label empty">Tidak ada tujuan yang meminta jenis pesan ini saat pesannya masuk.</p>

    <h2>Isi pesan</h2>
    <pre class="code">{{ JSON.stringify(data[0].body, null, 2) }}</pre>
    <p v-if="data[0].idempotency_key" class="soft wrap idem">Idempotency-Key: <code>{{ data[0].idempotency_key }}</code></p>
  </template>
</template>
<style scoped>
h1 { margin: 10px 0 4px; overflow-wrap: anywhere; }
.meta { margin-bottom: 20px; }
.meta b { font-weight: 600; margin-right: 10px; }
.meta span { margin-left: 10px; }
.resi { margin-bottom: 18px; }
header { display: grid; grid-template-columns: 1fr auto; border-bottom: 2px solid var(--ink); }
header > div { padding: 10px 20px; min-width: 0; }
.to { display: grid; }
.to a { font-weight: 700; font-size: 1.1rem; font-stretch: 86%; }
.state { border-left: 2px solid var(--ink); display: grid; gap: 4px; align-content: center; justify-items: start; min-width: 200px; font-size: .92rem; }
.after { margin: 12px 0 0; min-height: 34px; }
ol { margin-top: 12px; border-top: 1px solid var(--line); }
li { display: grid; grid-template-columns: 1.6em 130px 190px 90px 1fr; gap: 12px; padding: 7px 0; border-bottom: 1px solid var(--line); font-size: .94rem; align-items: baseline; }
li:last-child { border-bottom: 0; padding-bottom: 0; }
li code { max-height: 6.2em; overflow: auto; font-size: .82rem; color: var(--soft); }
.good { color: var(--ok); }
.bad { color: var(--bad); }
h2 { margin: 30px 0 10px; }
.idem { margin-top: 10px; }
@media (max-width: 720px) {
  header { grid-template-columns: 1fr; }
  header > div { padding: 9px 14px; }
  .state { border-left: 0; border-top: 1px solid var(--line); display: flex; align-items: center; gap: 10px; }
  li { grid-template-columns: 1.4em 1fr auto; gap: 2px 10px; }
  li b { grid-column: 2; grid-row: 2; }
  li code { grid-column: 2 / -1; }
  .meta span { margin-left: 0; display: block; }
}
</style>
