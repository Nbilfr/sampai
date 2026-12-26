<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { call, get, message, post, type AuditEntry, type Invite, type Member, type Role } from '../api'
import { fullTime, time } from '../format'
import { useLive } from '../live'
import CopyLine from '../parts/CopyLine.vue'
import type { ScheduleName } from '../schedule'
import { app, can, refresh, session, team } from '../session'

const router = useRouter()
const id = team.value!.id
const guest = !!team.value!.expires_at
const { data, error, reload } = useLive(() => Promise.all([
  get<{ members: Member[]; invites: Invite[] }>(`/teams/${id}/members`),
  can('pengelola') ? get<AuditEntry[]>(`/teams/${id}/audit`) : Promise.resolve([]),
]))
const failure = ref('')
const role = ref<Role>('pengembang')
const link = ref('')
const roles: [Role, string][] = [
  ['pembaca', 'melihat pesan dan tujuan'],
  ['pengembang', 'mengirim pesan dan mengatur tujuan'],
  ['pengelola', 'mengatur kunci API, aplikasi, dan anggota'],
  ['pemilik', 'semuanya, termasuk menghapus tim'],
]
const invitable = roles.slice(0, 3)
const me = computed(() => session.me?.user?.id)
const manage = (m: Member) => can('pemilik') || (can('pengelola') && m.role !== 'pemilik')
const names = computed(() => new Map(data.value?.[0].members.map((m) => [m.id, m.name])))

async function act(run: () => Promise<unknown>) {
  failure.value = ''
  try {
    await run()
  } catch (e) {
    failure.value = message(e)
  }
  await reload()
}
const setRole = (m: Member, e: Event) => act(async () => {
  await call('PATCH', `/teams/${id}/members/${m.id}`, { role: (e.target as HTMLSelectElement).value })
  if (m.id === me.value) await refresh()
})
const invite = () => act(async () => (link.value = (await post<{ url: string }>(`/teams/${id}/invites`, { role: role.value })).url))
function remove(m: Member) {
  const self = m.id === me.value
  if (!confirm(self ? 'Keluar dari tim ini?' : `Keluarkan ${m.name} dari tim?`)) return
  void act(async () => {
    await call('DELETE', `/teams/${id}/members/${m.id}`)
    if (self) {
      await refresh()
      await router.push('/aplikasi')
    }
  })
}

const appName = ref(app.value?.name ?? '')
const schedule = ref<ScheduleName>(app.value?.schedule ?? 'standar')
const saved = ref(false)
const saveApp = () => act(async () => {
  await call('PATCH', `/apps/${session.appId}`, { name: appName.value, schedule: schedule.value })
  await refresh()
  saved.value = true
})

const verbs: Record<string, string> = {
  'peran.diubah': 'mengubah peran', 'anggota.dikeluarkan': 'mengeluarkan', 'anggota.bergabung': 'bergabung', 'undangan.dibuat': 'membuat undangan',
  'undangan.dicabut': 'mencabut undangan', 'aplikasi.dibuat': 'membuat aplikasi', 'aplikasi.diubah': 'mengubah aplikasi', 'aplikasi.dihapus': 'menghapus aplikasi',
  'tujuan.dibuat': 'menambah tujuan', 'tujuan.diubah': 'mengubah tujuan', 'tujuan.dihapus': 'menghapus tujuan', 'tujuan.diaktifkan': 'mengaktifkan tujuan',
  'tujuan.dijeda': 'menjeda tujuan', 'tujuan.kirim-ulang': 'mengirim ulang', 'rahasia.dilihat': 'melihat rahasia', 'rahasia.diganti': 'mengganti rahasia',
  'kunci.dibuat': 'membuat kunci API', 'kunci.dicabut': 'mencabut kunci API',
}
const subject = (a: AuditEntry) => a.subject.replace(/usr_\w+/, (u) => names.value.get(u) ?? u)
</script>
<template>
  <h1>{{ team?.name }}</h1>
  <p v-if="error || failure" class="error gap" role="alert">{{ error || failure }}</p>
  <template v-if="data">
    <section class="label gap scroll">
      <table>
        <thead><tr><th>Anggota</th><th>Peran</th><th>Bergabung</th><th /></tr></thead>
        <tbody><tr v-for="m in data[0].members" :key="m.id">
          <td class="wrap"><b>{{ m.name }}</b><br /><span class="soft">{{ m.email ?? 'tanpa akun' }}</span></td>
          <td><select v-if="manage(m) && !guest" :value="m.role" :aria-label="`Peran ${m.name}`" @change="setRole(m, $event)">
            <option v-for="[r] in roles" :key="r" :disabled="r === 'pemilik' && !can('pemilik')">{{ r }}</option></select><span v-else>{{ m.role }}</span></td>
          <td class="num">{{ time(m.joined_at) }}</td>
          <td class="end"><button v-if="!guest && (manage(m) || m.id === me)" class="small" @click="remove(m)">{{ m.id === me ? 'Keluar tim' : 'Keluarkan' }}</button></td>
        </tr></tbody>
      </table>
    </section>

    <section v-if="can('pengelola')" class="label pad gap stack">
      <h2>Undang anggota</h2>
      <p v-if="guest">Undangan hanya tersedia untuk tim yang dibuat dengan akun.</p>
      <template v-else>
        <form class="add" @submit.prevent="invite">
          <label>Peran<select v-model="role"><option v-for="[r, d] in invitable" :key="r" :value="r">{{ r }}: {{ d }}</option></select></label>
          <button class="main">Buat tautan</button>
        </form>
        <template v-if="link"><p>Kirim tautan ini ke orangnya. Berlaku 7 hari untuk satu orang.</p><CopyLine :value="link" label="tautan undangan" /></template>
        <ul v-if="data[0].invites.length">
          <li v-for="i in data[0].invites" :key="i.id" class="row apart"><span>Undangan {{ i.role }}, berlaku sampai {{ fullTime(i.expires_at) }}</span>
            <button class="small" @click="act(() => call('DELETE', `/teams/${id}/invites/${i.id}`))">Cabut</button></li>
        </ul>
      </template>
    </section>

    <form v-if="can('pengelola')" class="label pad gap" @submit.prevent="saveApp" @input="saved = false">
      <h2>Aplikasi ini</h2>
      <label>Nama<input v-model="appName" required maxlength="80" /></label>
      <label>Jadwal kirim ulang<select v-model="schedule"><option value="standar">Standar: 10 percobaan dalam 3 hari</option><option value="cepat">Cepat: 6 percobaan dalam 2 menit, untuk uji coba</option></select></label>
      <div class="row"><button>Simpan</button><span v-if="saved" role="status">Tersimpan.</span></div>
    </form>

    <section v-if="data[1].length" class="label">
      <h2 class="pad log">Riwayat tindakan</h2>
      <ul class="audit"><li v-for="a in data[1]" :key="a.id"><span><b>{{ a.name ?? 'Akun terhapus' }}</b> {{ verbs[a.action] ?? a.action }} <span class="wrap">{{ subject(a) }}</span></span><time class="soft num">{{ time(a.at) }}</time></li></ul>
    </section>
  </template>
</template>
<style scoped>
h1 { margin-bottom: 18px; overflow-wrap: anywhere; }
form h2 { margin-bottom: 12px; }
.gap { margin-bottom: 18px; }
td select { margin: 0; width: auto; padding: 5px 8px; }
.end { text-align: right; }
.add { display: flex; gap: 12px; align-items: end; }
.add label { flex: 1; margin: 0; min-width: 0; }
.log { padding-bottom: 10px; }
.audit li { display: flex; justify-content: space-between; gap: 16px; padding: 8px 20px; border-top: 1px solid var(--line); }
.audit time { white-space: nowrap; }
@media (max-width: 560px) { .add { display: grid; } .audit li { padding: 8px 14px; } }
</style>
