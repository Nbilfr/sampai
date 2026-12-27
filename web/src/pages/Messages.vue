<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { get, message, type MessageRow, type Overview } from '../api'
import { num, statusText, time } from '../format'
import { useLive } from '../live'
import SendMessage from '../parts/SendMessage.vue'
import Sticker from '../parts/Sticker.vue'
import { can, session } from '../session'

const id = session.appId
const route = useRoute()
const router = useRouter()
const pageSize = 40
const q = (k: string) => (typeof route.query[k] === 'string' ? (route.query[k] as string) : '')
const status = computed(() => q('status'))
const type = computed(() => q('jenis'))
const search = ref('')
const older = ref<MessageRow[]>([])
const done = ref(false)
const error2 = ref('')
const sending = ref(false)

const url = (before = '') => `/apps/${id}/messages?` + new URLSearchParams({ status: status.value, type: type.value, before, limit: String(pageSize) })
const { data, error } = useLive(async () => {
  const [rows, o] = await Promise.all([get<MessageRow[]>(url()), get<Overview>(`/apps/${id}/overview?window=7h`)])
  return { rows, types: o.types }
}, () => {
  older.value = []
  done.value = false
  return [status.value, type.value]
})
// The first page moves as messages come in, so overlaps are dropped by id.
const rows = computed(() => {
  const first = data.value?.rows ?? []
  const seen = new Set(first.map((r) => r.id))
  return [...first, ...older.value.filter((r) => !seen.has(r.id))]
})
const more = computed(() => !done.value && rows.value.length >= pageSize)
async function loadMore() {
  try {
    const next = await get<MessageRow[]>(url(rows.value.at(-1)!.id))
    older.value = [...rows.value, ...next]
    done.value = next.length < pageSize
  } catch (e) {
    error2.value = message(e)
  }
}
const filter = (patch: Record<string, string>) => router.replace({ query: Object.fromEntries(Object.entries({ status: status.value, jenis: type.value, ...patch }).filter(([, v]) => v)) })
const value = (e: Event) => (e.target as HTMLSelectElement).value
const open = (m: string) => router.push(`/a/${id}/pesan/${m}`)
function sent(m: string) {
  sending.value = false
  if (m) void open(m)
}
</script>
<template>
  <div class="row apart head">
    <h1>Pesan</h1>
    <button v-if="can('pengembang')" class="main" @click="sending = true">Kirim pesan</button>
  </div>
  <div class="filters">
    <select :value="status" aria-label="Status kiriman" @change="filter({ status: value($event) })">
      <option value="">Semua status</option>
      <option v-for="(t, k) in statusText" :key="k" :value="k">{{ t }}</option>
    </select>
    <select :value="type" aria-label="Jenis pesan" @change="filter({ jenis: value($event) })">
      <option value="">Semua jenis</option>
      <option v-for="t in data?.types" :key="t">{{ t }}</option>
    </select>
    <form @submit.prevent="search.trim() && open(search.trim())"><input v-model="search" aria-label="Cari dengan ID pesan" placeholder="Buka ID pesan, psn_…" spellcheck="false" autocapitalize="off" /></form>
  </div>
  <p v-if="error || error2" class="error" role="alert">{{ error || error2 }}</p>
  <div v-if="data" class="label">
    <ul v-if="rows.length">
      <li v-for="m in rows" :key="m.id">
        <RouterLink :to="`/a/${id}/pesan/${m.id}`">
          <span class="type">{{ m.title || m.type }}<small v-if="m.title" class="soft">{{ m.type }}</small></span>
          <span class="state">
            <Sticker v-if="m.failed" kind="gagal">{{ num(m.failed) }} gagal</Sticker>
            <Sticker v-if="m.waiting" kind="menunggu">{{ num(m.waiting) }} menunggu</Sticker>
            <Sticker v-if="m.delivered" kind="sampai">{{ m.delivered === m.total ? 'Sampai semua' : `${num(m.delivered)} sampai` }}</Sticker>
            <span v-if="m.total === 0" class="soft">Tidak ada tujuan</span>
          </span>
          <span class="tries soft num">{{ num(m.attempts) }} percobaan</span>
          <time class="soft num" :datetime="m.created_at">{{ time(m.created_at) }}</time>
        </RouterLink>
      </li>
    </ul>
    <p v-else class="empty">{{ status || type ? 'Tidak ada pesan yang cocok dengan saringan ini.' : 'Belum ada pesan. Hubungkan GitHub di halaman Sumber, atau kirim lewat API.' }}</p>
  </div>
  <p v-if="more" class="more"><button @click="loadMore">Muat yang lebih lama</button></p>
  <SendMessage v-if="sending" :app="id" :types="data?.types ?? []" @close="sending = false" @sent="sent" />
</template>
<style scoped>
.head { margin-bottom: 16px; }
.filters { display: grid; grid-template-columns: 190px 230px 1fr; gap: 10px; margin-bottom: 14px; }
.filters select, .filters input { margin: 0; }
li + li { border-top: 1px solid var(--line); }
li a { display: grid; grid-template-columns: minmax(0, 1fr) auto 110px 130px; gap: 16px; align-items: center; padding: 10px 20px; text-decoration: none; }
li a:hover { background: #f3f4f7; }
.type { font-weight: 650; overflow-wrap: anywhere; }
.type small { display: block; font-weight: 400; font-size: .88rem; }
.state { display: flex; gap: 6px; flex-wrap: wrap; justify-content: end; }
time, .tries { text-align: right; font-size: .92rem; }
.more { text-align: center; margin-top: 18px; }
@media (max-width: 720px) {
  .filters { grid-template-columns: 1fr 1fr; }
  .filters form { grid-column: 1 / -1; }
  li a { grid-template-columns: minmax(0, 1fr) auto; gap: 4px 12px; padding: 11px 14px; }
  .state { grid-column: 1 / -1; grid-row: 2; justify-content: start; }
  .tries { grid-column: 2; grid-row: 2; align-self: center; }
  .state { grid-column: 1; }
}
</style>
