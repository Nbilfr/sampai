<script setup lang="ts">
import { computed, onScopeDispose, toRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { post } from '../api'
import { span } from '../format'
import { connect, online, useNow } from '../live'
import { app, refresh, session, team } from '../session'
import Missing from './Missing.vue'

const props = defineProps<{ app: string }>()
const route = useRoute()
const router = useRouter()
watch(() => props.app, (id) => (session.appId = id), { immediate: true })
onScopeDispose(() => (session.appId = ''))
connect(toRef(props, 'app'))
const now = useNow()
const left = computed(() => (team.value?.expires_at ? (Date.parse(team.value.expires_at) - now.value) / 1000 : null))

const tabs = [['', 'Ringkasan'], ['/pesan', 'Pesan'], ['/sumber', 'Sumber'], ['/tujuan', 'Tujuan'], ['/kunci', 'Kunci API'], ['/tim', 'Tim']] as const
const active = (path: string) => {
  const rest = route.path.slice(`/a/${props.app}`.length)
  return path === '' ? rest === '' || rest === '/' : rest.startsWith(path)
}
function pick(e: Event) {
  const v = (e.target as HTMLSelectElement).value
  void router.push(v === '' ? '/aplikasi' : `/a/${v}`)
}
async function leave() {
  await post('/logout')
  await refresh()
  await router.push('/')
}
</script>
<template>
  <Missing v-if="!app" />
  <div v-else>
    <header>
      <div class="bar">
        <RouterLink to="/" class="brand">Sampai</RouterLink>
        <select :value="props.app" aria-label="Aplikasi" @change="pick">
          <optgroup v-for="t in session.me?.teams" :key="t.id" :label="t.name">
            <option v-for="a in t.apps" :key="a.id" :value="a.id">{{ a.name }}</option>
          </optgroup>
          <option v-if="session.me?.user?.email" value="">Kelola aplikasi…</option>
        </select>
        <span class="end row">
          <RouterLink to="/panduan">Panduan</RouterLink>
          <button class="plain" @click="leave">Keluar</button>
        </span>
      </div>
      <nav aria-label="Bagian">
        <RouterLink v-for="[path, text] in tabs" :key="path" :to="`/a/${props.app}${path}`" :aria-current="active(path) ? 'page' : undefined">{{ text }}</RouterLink>
      </nav>
    </header>
    <p v-if="!online" class="strip note" role="status">Pembaruan langsung terputus. Mencoba menyambung lagi…</p>
    <p v-if="left !== null" class="strip guest">
      Mode tamu. Tim ini dihapus otomatis dalam {{ span(left) }}.
      <RouterLink v-if="session.me?.sign_up" to="/daftar">Buat akun</RouterLink>
    </p>
    <main><RouterView :key="props.app" /></main>
  </div>
</template>
<style scoped>
header { background: var(--paper); border-bottom: 2px solid var(--ink); position: sticky; top: 0; z-index: 5; }
.bar, nav, main { max-width: 1160px; margin: 0 auto; padding: 0 24px; }
.bar { display: flex; align-items: center; gap: 18px; padding-top: 12px; }
.brand { font-weight: 800; font-stretch: 78%; font-size: 1.4rem; text-decoration: none; }
select { width: auto; max-width: 240px; margin: 0; padding: 5px 8px; font-weight: 600; text-overflow: ellipsis; }
.end { margin-left: auto; gap: 14px; }
nav { display: flex; gap: 26px; padding-top: 8px; overflow-x: auto; scrollbar-width: none; }
nav a { text-decoration: none; font-weight: 600; padding: 7px 0 8px; border-bottom: 5px solid transparent; white-space: nowrap; color: var(--soft); }
nav a:hover { color: var(--ink); }
nav a[aria-current] { color: var(--ink); border-color: var(--ink); }
main { padding-top: 28px; padding-bottom: 70px; }
.strip { max-width: 1112px; margin: 16px auto 0; }
.guest { padding: 0 24px; max-width: 1160px; font-size: .95rem; color: var(--soft); }
.guest a { color: var(--ink); }
@media (max-width: 640px) {
  .bar, nav, main, .guest { padding-left: 14px; padding-right: 14px; }
  .bar { gap: 10px; }
  .end { gap: 4px; flex-wrap: nowrap; font-size: .95rem; }
  select { max-width: 34vw; font-size: 16px; }
  nav { gap: 20px; }
  main { padding-top: 20px; }
  .strip.note { margin-left: 14px; margin-right: 14px; }
}
</style>
