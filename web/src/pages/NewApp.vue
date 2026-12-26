<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { call, message, post, type App } from '../api'
import type { ScheduleName } from '../schedule'
import { can, refresh, session } from '../session'

const router = useRouter()
const teams = computed(() => session.me?.teams ?? [])
const allowed = computed(() => teams.value.filter((t) => can('pengelola', t.role)))
const team = ref(allowed.value[0]?.id ?? '')
const name = ref('')
const schedule = ref<ScheduleName>('standar')
const teamName = ref('')
const error = ref('')

async function create() {
  try {
    const app = await post<App>(`/teams/${team.value}/apps`, { name: name.value, schedule: schedule.value })
    await refresh()
    await router.push(`/a/${app.id}`)
  } catch (e) {
    error.value = message(e)
  }
}
async function createTeam() {
  try {
    const t = await call<{ id: string }>('POST', '/teams', { name: teamName.value })
    await refresh()
    team.value = t.id
    teamName.value = ''
  } catch (e) {
    error.value = message(e)
  }
}
</script>
<template>
  <main class="mid stack">
    <h1>Aplikasi</h1>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <section v-for="t in teams" :key="t.id" class="label">
      <h2 class="pad">{{ t.name }}</h2>
      <ul>
        <li v-for="a in t.apps" :key="a.id"><RouterLink :to="`/a/${a.id}`">{{ a.name }}</RouterLink></li>
        <li v-if="t.apps.length === 0" class="soft">Belum ada aplikasi.</li>
      </ul>
    </section>
    <form v-if="allowed.length" class="label pad" @submit.prevent="create">
      <h2>Aplikasi baru</h2>
      <p class="hint">Satu aplikasi punya tujuan, pesan, dan kunci API sendiri.</p>
      <label>Nama<input v-model="name" required maxlength="80" placeholder="Toko daring" /></label>
      <label v-if="allowed.length > 1">Tim<select v-model="team"><option v-for="t in allowed" :key="t.id" :value="t.id">{{ t.name }}</option></select></label>
      <label>Jadwal kirim ulang<select v-model="schedule">
        <option value="standar">Standar: 10 percobaan dalam 3 hari</option>
        <option value="cepat">Cepat: 6 percobaan dalam 2 menit, untuk uji coba</option>
      </select></label>
      <button class="main">Buat aplikasi</button>
    </form>
    <form v-if="session.me?.user?.email" class="label pad" @submit.prevent="createTeam">
      <h2>Tim baru</h2>
      <label>Nama tim<input v-model="teamName" required maxlength="80" /></label>
      <button>Buat tim</button>
    </form>
  </main>
</template>
<style scoped>
.mid { max-width: 620px; margin: 0 auto; padding: 32px 16px 60px; }
h2.pad { padding-bottom: 8px; }
li { padding: 10px 20px; border-top: 1px solid var(--line); font-weight: 600; }
form h2 { margin-bottom: 10px; }
.hint { margin-bottom: 14px; }
</style>
