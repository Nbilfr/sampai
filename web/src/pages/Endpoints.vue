<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { get, type Endpoint } from '../api'
import { num, where } from '../format'
import { useLive } from '../live'
import EndpointForm from '../parts/EndpointForm.vue'
import EndpointState from '../parts/EndpointState.vue'
import { can, session } from '../session'

const id = session.appId
const router = useRouter()
const adding = ref(false)
const { data, error } = useLive(() => get<Endpoint[]>(`/apps/${id}/endpoints`))
</script>
<template>
  <div class="row apart head">
    <h1>Tujuan</h1>
    <button v-if="can('pengembang')" class="main" @click="adding = true">Tambah tujuan</button>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="data">
    <ul v-if="data.length">
      <li v-for="e in data" :key="e.id">
        <RouterLink class="label" :to="`/a/${id}/tujuan/${e.id}`">
          <div class="name"><h2>{{ e.description }}</h2><EndpointState :e="e" /></div>
          <div><span class="soft">Alamat</span><span class="wrap">{{ e.receiver ? 'Penerima uji bawaan' : where(e) }}</span></div>
          <div><span class="soft">Jenis pesan</span><span class="wrap">{{ e.event_types.join(', ') || 'Semua' }}</span></div>
          <div class="num"><span class="soft">Antrean</span><span>{{ num(e.waiting) }} menunggu<template v-if="e.failed">, {{ num(e.failed) }} gagal</template></span></div>
        </RouterLink>
      </li>
    </ul>
    <p v-else class="label empty">Belum ada tujuan. Tambahkan channel Discord, chat Telegram, atau server yang mau menerima pesan.</p>
  </template>
  <EndpointForm v-if="adding" :app="id" @close="adding = false" @saved="router.push(`/a/${id}/tujuan/${$event}`)" />
</template>
<style scoped>
.head { margin-bottom: 18px; }
ul { display: grid; gap: 14px; }
li a { display: grid; grid-template-columns: 1.3fr 1.4fr 1.3fr 1fr; text-decoration: none; }
li a:hover { background: #f7f8fa; }
li a > div { padding: 12px 18px 14px; display: grid; gap: 3px; align-content: start; min-width: 0; }
li a > div + div { border-left: 2px solid var(--ink); }
li .soft { font-size: .88rem; }
.name { justify-items: start; gap: 7px !important; }
h2 { overflow-wrap: anywhere; font-size: 1.2rem; }
@media (max-width: 820px) {
  li a { grid-template-columns: 1fr; }
  li a > div { grid-template-columns: 110px 1fr; padding: 8px 14px; }
  li a > div + div { border-left: 0; border-top: 1px solid var(--line); }
  .name { grid-template-columns: 1fr auto !important; align-items: center; padding: 11px 14px !important; }
}
</style>
