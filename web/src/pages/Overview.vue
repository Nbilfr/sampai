<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { get, type Endpoint, type Overview } from '../api'
import { kinds, num, span } from '../format'
import { useLive, useNow } from '../live'
import Lanes from '../parts/Lanes.vue'
import SendMessage from '../parts/SendMessage.vue'
import { can, session, team } from '../session'

const router = useRouter()
const id = session.appId
const base = `/a/${id}`
const range = ref<'5m' | '1j' | '24j' | '7h'>(team.value?.expires_at ? '5m' : '24j')
const ranges = { '5m': '5 menit', '1j': '1 jam', '24j': '24 jam', '7h': '7 hari' } as const
const { data, error, reload } = useLive(
  () => Promise.all([get<Overview>(`/apps/${id}/overview?window=${range.value}`), get<Endpoint[]>(`/apps/${id}/endpoints`)]),
  () => range.value,
)
const now = useNow()
// The slices move on even when nothing happens.
let loaded = Date.now()
watch(data, () => (loaded = Date.now()))
watch(now, (t) => {
  if (!document.hidden && t - loaded >= (range.value === '5m' ? 5000 : 60000)) void reload()
})
const sending = ref(false)

const deliveries = computed(() => (data.value ? data.value[0].delivered + data.value[0].waiting + data.value[0].failed : 0))
const attention = computed(() => (data.value?.[1] ?? []).flatMap((e) => {
  if (e.status === 'belum' && e.kind !== 'webhook') return [{ e, text: `${kinds[e.kind]} menolak aksesnya. ${num(e.waiting)} kiriman menunggu sampai disambungkan lagi.` }]
  if (e.status === 'belum') return [{ e, text: `Alamatnya belum diverifikasi, jadi ${num(e.waiting)} kiriman menunggu.` }]
  if (e.status === 'mati') return [{ e, text: e.status_reason === '410' ? 'Servernya menjawab 410, artinya tidak mau menerima webhook lagi.' : 'Dimatikan karena gagal terus tanpa satu pun kiriman yang diterima.' }]
  if (e.open_until) return [{ e, text: `Gagal ${e.failures} kali beruntun. Dicoba lagi ${Date.parse(e.open_until) > now.value ? 'dalam ' + span((Date.parse(e.open_until) - now.value) / 1000) : 'sebentar lagi'}, ${num(e.waiting)} kiriman menunggu.` }]
  if (e.failed > 0) return [{ e, text: `${num(e.failed)} kiriman gagal setelah semua percobaan habis. Bisa dikirim ulang.` }]
  return []
}))
function sent(msg: string) {
  sending.value = false
  if (msg) void router.push(`${base}/pesan/${msg}`)
}
</script>
<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="data">
    <div class="head">
      <h1 v-if="data[0].messages === 0">Belum ada pesan dalam {{ ranges[range] }} terakhir</h1>
      <h1 v-else-if="deliveries === 0">{{ num(data[0].messages) }} pesan masuk, tapi tidak ada tujuan yang memintanya</h1>
      <h1 v-else class="num">{{ num(data[0].delivered) }} dari {{ num(deliveries) }} kiriman sampai<template v-if="data[0].waiting">, {{ num(data[0].waiting) }} menunggu</template><template v-if="data[0].failed">, {{ num(data[0].failed) }} gagal</template></h1>
      <div class="row">
        <select v-model="range" aria-label="Rentang waktu"><option v-for="(t, k) in ranges" :key="k" :value="k">{{ t }} terakhir</option></select>
        <button v-if="can('pengembang')" class="main" @click="sending = true">Kirim pesan</button>
      </div>
    </div>

    <section v-if="attention.length" class="label attention" aria-label="Perlu dilihat">
      <h2>Perlu dilihat</h2>
      <ul>
        <li v-for="a in attention" :key="a.e.id"><RouterLink :to="`${base}/tujuan/${a.e.id}`">{{ a.e.description }}</RouterLink><span class="num">{{ a.text }}</span></li>
      </ul>
    </section>

    <Lanes v-if="data[1].length" :data="data[0]" :endpoints="data[1]" :base="base" />
    <div v-else class="label start">
      <h2>Sambungkan dua ujungnya</h2>
      <ol>
        <li><div><b>Dari mana pesannya datang</b><p>GitHub, atau aplikasimu sendiri lewat API.</p></div><RouterLink class="button" :to="`${base}/sumber`">Atur sumber</RouterLink></li>
        <li><div><b>Ke mana pesannya dikirim</b><p>Channel Discord, chat Telegram, atau server lain.</p></div><RouterLink class="button" :to="`${base}/tujuan`">Tambah tujuan</RouterLink></li>
      </ol>
    </div>
    <SendMessage v-if="sending" :app="id" :types="data[0].types" @close="sending = false" @sent="sent" />
  </template>
</template>
<style scoped>
.head { display: flex; justify-content: space-between; align-items: end; gap: 16px 30px; margin-bottom: 22px; flex-wrap: wrap; }
.head h1 { flex: 1 1 400px; }
.head select { width: auto; margin: 0; }
.attention { margin-bottom: 20px; border-left-width: 10px; border-color: var(--ink); border-left-color: var(--bad); }
.attention h2 { padding: 12px 18px 4px; font-size: 1.1rem; }
.attention li { padding: 9px 18px; display: flex; gap: 4px 16px; flex-wrap: wrap; }
li + li { border-top: 1px solid var(--line); }
.attention li a { font-weight: 650; flex: 0 0 200px; }
.attention li span { flex: 1 1 300px; }
.start h2 { padding: 16px 20px 12px; border-bottom: 2px solid var(--ink); }
.start li { display: flex; flex-wrap: wrap; gap: 10px 24px; align-items: center; justify-content: space-between; padding: 14px 20px; }
.start li div { flex: 1 1 260px; }
</style>
