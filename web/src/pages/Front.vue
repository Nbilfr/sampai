<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { message, post } from '../api'
import { span } from '../format'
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
    await router.push(`/a/${app}`)
  } catch (e) {
    error.value = message(e)
    busy.value = false
  }
}
const home = computed(() => {
  const app = session.me?.teams?.flatMap((t) => t.apps)[0]
  return app ? `/a/${app.id}` : '/aplikasi'
})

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
        <h1>Server tujuan mati. Pesannya tetap sampai.</h1>
        <div class="say">
          <p>Sampai mengirim webhook dari aplikasimu ke server mana pun, mengulangnya kalau gagal, dan mencatat setiap percobaan.</p>
          <div class="row">
            <button v-if="!session.me || session.me.guests" class="main" :disabled="busy" @click="tryIt">{{ busy ? 'Menyiapkan…' : 'Coba tanpa daftar' }}</button>
            <RouterLink v-if="session.me?.sign_up" class="button" to="/daftar">Buat akun</RouterLink>
          </div>
          <p v-if="error" class="error" role="alert">{{ error }}</p>
        </div>
      </section>

      <section class="label resi" aria-labelledby="simulasi">
        <div class="cells">
          <div><span class="soft">Pesan</span><b>pembayaran.berhasil</b></div>
          <div><span class="soft">Tujuan</span><b>Pembukuan</b></div>
          <div class="state" aria-live="polite">
            <span class="soft">Hasil</span>
            <span v-if="result.arrived !== null"><Sticker kind="sampai">Sampai</Sticker> <b>percobaan ke-{{ attempts.length }}</b></span>
            <span v-else><Sticker kind="gagal">Gagal</Sticker> <b>{{ total }} percobaan habis</b></span>
          </div>
        </div>
        <div class="pad">
          <AttemptStrip :attempts="attempts" :end="end" :down="down" />
          <label id="simulasi" class="slide">
            Server tujuan mati selama {{ outage === 0 ? '0 detik' : span(outage) }}
            <input v-model.number="slider" type="range" min="0" max="1000" :aria-valuetext="span(outage)" />
          </label>
          <p class="out">
            <template v-if="result.arrived === 0">Langsung diterima.</template>
            <template v-else-if="result.arrived !== null">Diterima {{ span(result.arrived) }} setelah dikirim.</template>
            <template v-else>Setelah tiga hari pesan ditandai gagal dan bisa dikirim ulang dari dasbor.</template>
          </p>
        </div>
      </section>

      <section class="facts">
        <div>
          <h2>Diterima berarti tersimpan</h2>
          <p>API baru menjawab setelah pesan dan daftar tujuannya masuk ke PostgreSQL dalam satu transaksi. Kalau proses pengirim mati di tengah jalan, proses lain mengambil alih kirimannya.</p>
        </div>
        <div>
          <h2>Satu server rusak tidak mengganggu yang lain</h2>
          <p>Tiap tujuan punya jatah kiriman sendiri. Lima kegagalan berturut-turut menghentikan kiriman ke sana untuk sementara, lalu satu pesan dikirim untuk memeriksa apakah servernya sudah pulih.</p>
        </div>
        <div>
          <h2>Penerima bisa memeriksa pengirimnya</h2>
          <p>Setiap permintaan ditandatangani mengikuti spesifikasi Standard Webhooks. Alamat baru harus membuktikan bahwa ia memegang rahasianya sebelum menerima pesan pertama.</p>
        </div>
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
.facts { display: grid; grid-template-columns: repeat(3, 1fr); gap: 36px; padding: 62px 0 70px; }
.facts h2 { margin-bottom: 8px; }
footer { border-top: 2px solid var(--ink); padding-top: 16px; }
@media (max-width: 800px) {
  .page { padding: 14px 16px 24px; }
  .hero { grid-template-columns: 1fr; padding: 30px 0 28px; }
  .facts { grid-template-columns: 1fr; gap: 26px; padding: 40px 0 46px; }
  .cells { grid-template-columns: auto 1fr; }
  .cells > div { padding: 9px 14px 10px; }
  .cells > .state { grid-column: 1 / -1; border-left: 0; border-top: 2px solid var(--ink); }
}
</style>
