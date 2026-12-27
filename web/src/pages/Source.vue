<script setup lang="ts">
import { ref } from 'vue'
import { call, get, message, post, type Source } from '../api'
import { fullTime, time } from '../format'
import { useLive } from '../live'
import CopyLine from '../parts/CopyLine.vue'
import Modal from '../parts/Modal.vue'
import { can, session } from '../session'

const app = session.appId
const path = `/apps/${app}/github`
const { data, error, reload } = useLive(async () => ({ source: await get<Source | null>(path) }))
const secret = ref('')
const failure = ref('')
const busy = ref(false)
const deleting = ref(false)

async function act(run: () => Promise<unknown>) {
  busy.value = true
  failure.value = ''
  try {
    await run()
  } catch (e) {
    failure.value = message(e)
  }
  busy.value = false
  await reload()
}
const show = async () => (secret.value = (await get<{ secret: string }>(`${path}/secret`)).secret)
const create = () => act(async () => {
  await post(path)
  await show()
})
const rotate = () => act(async () => {
  await post(`${path}/secret`)
  await show()
})
const remove = () => act(async () => {
  await call('DELETE', path)
  secret.value = ''
  deleting.value = false
})
</script>
<template>
  <h1>Sumber</h1>
  <p v-if="error || failure" class="error" role="alert">{{ error || failure }}</p>
  <template v-if="data">
    <section class="label">
      <header class="pad row apart">
        <h2>GitHub</h2>
        <p v-if="data.source?.last_at" class="num">Terakhir: <b>{{ data.source.last_type }}</b> dari {{ data.source.last_repo || 'GitHub' }}, {{ time(data.source.last_at) }}</p>
        <p v-else-if="data.source" class="soft">Belum ada event yang masuk</p>
      </header>
      <div v-if="!data.source" class="pad stack">
        <p>Push, pull request, issue, rilis, dan hasil CI dari repo kamu diteruskan ke semua tujuan di aplikasi ini. Satu alamat bisa dipakai untuk beberapa repo.</p>
        <button v-if="can('pengembang')" class="main" :disabled="busy" @click="create">Hubungkan GitHub</button>
      </div>
      <template v-else>
        <p v-if="data.source.rejected_at" class="note warn">Ada kiriman yang ditolak pada {{ time(data.source.rejected_at) }} karena tanda tangannya tidak cocok. Isi Secret di GitHub dengan rahasia di bawah.</p>
        <ol>
          <li><p>Di repo GitHub, buka <b>Settings</b>, <b>Webhooks</b>, lalu <b>Add webhook</b>.</p></li>
          <li><p>Isi <b>Payload URL</b> dengan alamat ini.</p><CopyLine :value="data.source.url" label="alamat" /></li>
          <li>
            <p>Isi <b>Secret</b> dengan rahasia ini. Tanpa rahasia yang sama, kirimannya ditolak.</p>
            <CopyLine v-if="secret" :value="secret" label="rahasia" />
            <button v-else-if="can('pengembang')" class="small" :disabled="busy" @click="act(show)">Lihat rahasia</button>
            <p v-if="data.source.old_secret_until" class="soft">Rahasia lama masih diterima sampai {{ fullTime(data.source.old_secret_until) }}.</p>
          </li>
          <li><p>Pilih <b>Content type</b> application/json, pilih event yang mau dikirim, lalu simpan. GitHub langsung mengirim satu ping, dan ping itu muncul di sini.</p></li>
        </ol>
        <div v-if="can('pengembang')" class="pad row foot">
          <button class="small" :disabled="busy" @click="rotate">Ganti rahasia</button>
          <button class="small danger" @click="deleting = true">Lepas GitHub</button>
        </div>
      </template>
    </section>

    <section class="label pad stack own">
      <h2>Aplikasi sendiri</h2>
      <p>Kirim pesan apa pun lewat satu permintaan HTTP. Buat kuncinya di <RouterLink :to="`/a/${app}/kunci`">Kunci API</RouterLink>, lalu ikuti contoh di <RouterLink to="/panduan">Panduan</RouterLink>.</p>
    </section>
    <Modal v-if="deleting" title="Lepas GitHub?" @close="deleting = false">
      <p>Alamat dan rahasianya langsung tidak berlaku. Pesan yang sudah masuk tetap ada. Hapus juga webhook-nya di GitHub.</p>
      <button class="danger del" :disabled="busy" @click="remove">Lepas</button>
    </Modal>
  </template>
</template>
<style scoped>
h1 { margin-bottom: 18px; }
header { border-bottom: 2px solid var(--ink); }
ol { counter-reset: n; }
li { counter-increment: n; display: grid; grid-template-columns: minmax(0, 1fr); gap: 9px; justify-items: start; padding: 14px 20px 15px 54px; position: relative; }
li::before { content: counter(n); position: absolute; left: 20px; top: 14px; font-weight: 750; font-stretch: 82%; font-size: 1.1rem; }
li + li { border-top: 1px solid var(--line); }
li .copy { width: 100%; }
.warn { margin: 16px 20px 4px; }
.foot { border-top: 2px solid var(--ink); }
.own { margin-top: 18px; }
.del { margin-top: 18px; }
@media (max-width: 640px) {
  li { padding: 12px 14px 13px 42px; }
  li::before { left: 14px; top: 12px; }
  .warn { margin: 14px 14px 2px; }
}
</style>
