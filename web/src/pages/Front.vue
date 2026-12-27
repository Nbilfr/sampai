<script setup lang="ts">
import { computed, onScopeDispose, ref } from 'vue'
import { useRouter } from 'vue-router'
import { get, message, post, type FrontMessage } from '../api'
import { kinds, span, statusText, time } from '../format'
import AttemptStrip from '../parts/AttemptStrip.vue'
import Sticker from '../parts/Sticker.vue'
import { attemptTimes, outcome, position } from '../schedule'
import { refresh, session } from '../session'

const router = useRouter()
const busy = ref(false)
const error = ref('')
async function tryIt() {
  busy.value = true
  error.value = ''
  try {
    const { app } = await post<{ app: string }>('/guest')
    await refresh()
    await router.push(`/a/${app}/sumber`)
  } catch (e) {
    error.value = message(e)
    busy.value = false
  }
}
const home = computed(() => {
  const app = session.me?.teams?.flatMap((t) => t.apps)[0]
  return app ? `/a/${app.id}` : '/aplikasi'
})

// The latest real deliveries of the app that watches this project's own
// repositories. Nothing is shown when there are none.
const log = ref<FrontMessage[]>([])
const load = () => get<FrontMessage[]>('/front').then((l) => (log.value = l), () => undefined)
void load()
const back = () => { if (!document.hidden) void load() }
document.addEventListener('visibilitychange', back)
onScopeDispose(() => document.removeEventListener('visibilitychange', back))
function story(m: FrontMessage, d: FrontMessage['deliveries'][number]): string {
  const n = d.attempts.length
  if (d.status !== 'sampai' || !d.finished_at) return n ? `${n} percobaan` : ''
  const seconds = (Date.parse(d.finished_at) - Date.parse(m.created_at)) / 1000
  const after = seconds < 1 ? 'dalam 1 detik' : `setelah ${span(seconds)}`
  return n > 1 ? `percobaan ke-${n}, ${after}` : after
}

const end = 4 * 86400
const slider = ref(565)
// The slider runs along the same axis as the strip.
const outage = computed(() => (slider.value === 0 ? 0 : Math.round(Math.expm1((slider.value / 1000) * Math.log1p(end)))))
const result = computed(() => outcome('standar', outage.value))
const attempts = computed(() => [
  ...result.value.failed.map((at) => ({ at, ok: false })),
  ...(result.value.arrived === null ? [] : [{ at: result.value.arrived, ok: true }]),
])
const total = attemptTimes('standar').length
const down = computed(() => (position(outage.value, end) > 0 ? outage.value : 0))
</script>

<template>
  <div class="page">
    <header class="row apart top">
      <strong class="brand">Sampai</strong>
      <nav class="row">
        <RouterLink to="/panduan">Panduan</RouterLink>
        <RouterLink v-if="session.me?.user" class="button small" :to="home">Buka dasbor</RouterLink>
        <RouterLink v-else to="/masuk">Masuk</RouterLink>
      </nav>
    </header>

    <main>
      <section class="hero">
        <h1>Kabar dari GitHub, sampai ke chat timmu.</h1>
        <div class="say">
          <p>Sampai meneruskan push, PR, issue, dan hasil CI ke Discord, Telegram, atau server lain. Kalau tujuannya mati, pesannya diulang sampai tiga hari.</p>
          <div class="row">
            <button v-if="!session.me || session.me.guests" class="main" :disabled="busy" @click="tryIt">{{ busy ? 'Menyiapkan…' : 'Hubungkan repo' }}</button>
            <RouterLink v-if="session.me?.sign_up" class="button" to="/daftar">Buat akun</RouterLink>
          </div>
          <p v-if="!session.me?.user && session.me?.guests" class="soft try">Bisa langsung dipakai tanpa akun. Datanya dihapus setelah 24 jam.</p>
          <p v-if="error" class="error" role="alert">{{ error }}</p>
        </div>
      </section>

      <section v-if="log.length" class="log" aria-labelledby="catatan">
        <h2 id="catatan">Kiriman terakhir dari repo proyek ini</h2>
        <ul class="label">
          <li v-for="m in log" :key="m.created_at + m.title">
            <div class="what">
              <a v-if="m.url" :href="m.url" target="_blank" rel="noopener">{{ m.title }}</a><b v-else>{{ m.title }}</b>
              <span v-for="(l, i) in m.lines.slice(0, 3)" :key="i" class="soft"><code v-if="l.code">{{ l.code }}</code> {{ l.text }}</span>
            </div>
            <div class="went">
              <span v-for="(d, i) in m.deliveries" :key="i"><Sticker :kind="d.status">{{ kinds[d.kind] }}: {{ statusText[d.status].toLowerCase() }}</Sticker> <span class="num">{{ story(m, d) }}</span></span>
              <time class="soft num" :datetime="m.created_at">{{ time(m.created_at) }}</time>
            </div>
          </li>
        </ul>
      </section>

      <section class="calc">
      <h2>Kalau tujuannya mati, kapan pesannya sampai?</h2>
      <div class="label resi" role="group" aria-labelledby="simulasi">
        <div class="cells">
          <div><span class="soft">Jadwal</span><b>{{ total }} percobaan dalam 3 hari</b></div>
          <div><span class="soft">Tujuan mati</span><b>{{ outage === 0 ? 'Tidak' : span(outage) }}</b></div>
          <div class="state" aria-live="polite">
            <span class="soft">Hasil</span>
            <span v-if="result.arrived !== null"><Sticker kind="sampai">Sampai</Sticker> <b>percobaan ke-{{ attempts.length }}</b></span>
            <span v-else><Sticker kind="gagal">Gagal</Sticker> <b>{{ total }} percobaan habis</b></span>
          </div>
        </div>
        <div class="pad">
          <AttemptStrip :attempts="attempts" :end="end" :down="down" />
          <label id="simulasi" class="slide">
            Geser lama matinya
            <input v-model.number="slider" type="range" min="0" max="1000" :aria-valuetext="span(outage)" />
          </label>
          <p class="out">
            <template v-if="result.arrived === 0">Langsung diterima.</template>
            <template v-else-if="result.arrived !== null">Diterima {{ span(result.arrived) }} setelah dikirim.</template>
            <template v-else>Setelah tiga hari pesan ditandai gagal dan bisa dikirim ulang dari dasbor.</template>
          </p>
        </div>
      </div>
      </section>

      <section class="cases">
        <h2>Yang terjadi kalau ada yang salah</h2>
        <dl class="label">
          <div><dt>Webhook Discord dihapus</dt><dd>Kiriman berhenti pada percobaan pertama. Pesan menunggu, lalu dikirim setelah kamu memasang alamat baru.</dd></div>
          <div><dt>Telegram minta pelan-pelan</dt><dd>Chat itu dijeda selama waktu yang diminta. Jatah pengulangannya tidak berkurang.</dd></div>
          <div><dt>Satu server rusak</dt><dd>Lima kegagalan beruntun menghentikan kiriman ke sana untuk sementara. Tujuan lain jalan terus.</dd></div>
          <div><dt>Proses pengirim mati</dt><dd>Kirimannya diambil alih proses lain setelah 45 detik. Pesan yang sama bisa tiba dua kali.</dd></div>
          <div><dt>Ada yang meniru GitHub</dt><dd>Tanda tangan diperiksa sebelum isinya dibaca. Yang tidak cocok ditolak dan tidak disimpan.</dd></div>
        </dl>
      </section>
    </main>
    <footer class="row apart soft">
      <span>Dibuat oleh <a href="https://nabilfaize.vercel.app">Nabil Faize Rabbaani</a></span>
      <a href="https://github.com/Nbilfr/sampai">Kode sumber</a>
    </footer>
  </div>
</template>

<style scoped>
.page { max-width: 1120px; margin: 0 auto; padding: 18px 24px 30px; }
.top { padding-bottom: 14px; }
.top .row { gap: 22px; }
.brand { font-stretch: 78%; font-weight: 800; font-size: 1.5rem; }
.hero { display: grid; grid-template-columns: 1.35fr 1fr; gap: 24px 56px; align-items: end; padding: 54px 0 40px; }
h1 { font-size: clamp(2.6rem, 6.4vw, 4.7rem); font-stretch: 72%; font-weight: 800; line-height: .98; letter-spacing: -.012em; }
.say { font-size: 1.1rem; display: grid; gap: 18px; }
.cells { display: grid; grid-template-columns: 1.2fr 1fr 1.4fr; border-bottom: 2px solid var(--ink); }
.cells > div { padding: 11px 20px 12px; display: grid; gap: 2px; align-content: start; min-width: 0; }
.cells > div + div { border-left: 2px solid var(--ink); }
.cells .soft { font-size: .88rem; }
.cells b { font-stretch: 84%; font-size: 1.15rem; overflow-wrap: anywhere; }
.resi .pad { padding-top: 26px; }
.slide { margin: 20px 0 0; font-size: 1.05rem; font-variant-numeric: tabular-nums; }
.slide input { margin-top: 8px; height: 28px; cursor: ew-resize; }
.out { margin-top: 8px; min-height: 1.5em; font-variant-numeric: tabular-nums; }
.try { font-size: .95rem; margin-top: -6px; }
.log, .calc { margin-bottom: 52px; }
main h2 { margin-bottom: 14px; }
.log li { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 6px 28px; padding: 13px 20px; }
.log li + li { border-top: 1px solid var(--line); }
.what, .went { display: grid; gap: 3px; align-content: start; min-width: 0; }
.what > * { overflow-wrap: anywhere; }
.what a, .what b { font-weight: 650; }
.what span { font-size: .94rem; }
.went { justify-items: end; font-size: .92rem; }
.cases { padding-bottom: 66px; }
.cases dl > div { display: grid; grid-template-columns: 300px 1fr; gap: 4px 24px; padding: 13px 20px; }
.cases dl > div + div { border-top: 1px solid var(--line); }
dt { font-weight: 650; }
footer { border-top: 2px solid var(--ink); padding-top: 16px; }
@media (max-width: 800px) {
  .page { padding: 14px 16px 24px; }
  .hero { grid-template-columns: 1fr; padding: 30px 0 28px; }
  .log li, .cases dl > div { grid-template-columns: minmax(0, 1fr); padding: 12px 14px; }
  .went { justify-items: start; }
  .log, .calc { margin-bottom: 40px; }
  .cases { padding-bottom: 44px; }
  .cells { grid-template-columns: 1fr 1fr; }
  .cells > div { padding: 9px 14px 10px; }
  .cells > .state { grid-column: 1 / -1; border-left: 0; border-top: 2px solid var(--ink); }
}
</style>
