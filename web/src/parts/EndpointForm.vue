<script setup lang="ts">
import { computed, ref } from 'vue'
import { call, message, post, type Endpoint, type FoundChats, type Kind, type ReceiverMode } from '../api'
import { modes } from '../format'
import { team } from '../session'
import Modal from './Modal.vue'

const props = defineProps<{ app: string; endpoint?: Endpoint }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const e = props.endpoint
const guest = !!team.value?.expires_at
const kind = ref<Kind | 'uji'>(e ? (e.receiver ? 'uji' : e.kind) : 'discord')
const chat = computed(() => kind.value === 'discord' || kind.value === 'telegram')
const mode = ref<ReceiverMode>('terima')
const url = ref(e?.kind === 'webhook' ? e.url : '')
const discord = ref('')
const token = ref('')
const place = ref('')
const topic = ref('')
const found = ref<FoundChats | null>(null)
const description = ref(e?.description ?? '')
const types = ref(e?.event_types.join('\n') ?? '')
const concurrency = ref(e?.max_concurrency ?? 5)
const error = ref('')
const busy = ref(false)

async function run(f: () => Promise<void>) {
  busy.value = true
  error.value = ''
  try {
    await f()
  } catch (x) {
    error.value = message(x)
  }
  busy.value = false
}
const find = () => run(async () => {
  found.value = await post<FoundChats>(`/apps/${props.app}/telegram/chats`, { token: token.value.trim() })
  if (found.value.chats.length && !found.value.chats.some((c) => c.id === place.value)) place.value = found.value.chats[0]!.id
})
const save = () => run(async () => {
  const body = {
    description: description.value, event_types: types.value.split(/[\s,]+/).filter(Boolean), max_concurrency: chat.value ? 1 : concurrency.value,
    ...(kind.value === 'webhook' ? { url: url.value.trim() } : {}),
    ...(kind.value === 'uji' ? (e ? { url: e.url } : { receiver: mode.value }) : {}),
    ...(kind.value === 'discord' ? { kind: 'discord', discord_url: discord.value.trim() } : {}),
    ...(kind.value === 'telegram' ? { kind: 'telegram', telegram_token: token.value.trim(), telegram_chat: place.value.trim(), telegram_topic: topic.value.trim() } : {}),
  }
  const path = `/apps/${props.app}/endpoints`
  if (e) await call('PATCH', `${path}/${e.id}`, body)
  emit('saved', e ? e.id : (await call<{ id: string }>('POST', path, body)).id)
})
const chatTypes = { private: 'pribadi', group: 'grup', supergroup: 'grup', channel: 'kanal' }
</script>
<template>
  <Modal :title="e ? 'Ubah tujuan' : 'Tujuan baru'" @close="emit('close')">
    <form @submit.prevent="save">
      <fieldset v-if="!e">
        <legend>Kirim ke mana?</legend>
        <div class="kinds">
          <label :class="{ on: kind === 'discord' }"><input v-model="kind" type="radio" value="discord" />Discord</label>
          <label :class="{ on: kind === 'telegram' }"><input v-model="kind" type="radio" value="telegram" />Telegram</label>
          <label :class="{ on: kind === 'webhook' }"><input v-model="kind" type="radio" value="webhook" />Server</label>
          <label :class="{ on: kind === 'uji' }"><input v-model="kind" type="radio" value="uji" />Penerima uji</label>
        </div>
      </fieldset>

      <template v-if="kind === 'discord'">
        <label>Alamat webhook<input v-model="discord" type="password" autocomplete="off" :required="!e" placeholder="https://discord.com/api/webhooks/…" spellcheck="false" />
          <small v-if="e">Kosongkan kalau channelnya tetap.</small>
          <small v-else>Di Discord: Edit Channel, Integrations, Webhooks, New Webhook, lalu Copy Webhook URL.</small></label>
      </template>
      <template v-else-if="kind === 'telegram'">
        <label>Token bot<input v-model="token" type="password" autocomplete="off" :required="!e" placeholder="123456789:…" spellcheck="false" />
          <small v-if="e">Kosongkan kalau botnya tetap.</small>
          <small v-else>Buat bot lewat <a href="https://t.me/BotFather" target="_blank" rel="noopener">@BotFather</a> dengan perintah /newbot. Lalu kirim satu pesan ke bot itu, atau tambahkan ke grupmu.</small></label>
        <div v-if="token" class="find">
          <button type="button" class="small" :disabled="busy" @click="find">Cari chat</button>
          <p v-if="found && !found.chats.length">Belum ada chat. <a v-if="found.bot" :href="`https://t.me/${found.bot}`" target="_blank" rel="noopener">Buka @{{ found.bot }}</a> dan kirim pesan apa saja, lalu cari lagi.</p>
        </div>
        <label v-if="found?.chats.length">Chat<select v-model="place"><option v-for="c in found.chats" :key="c.id" :value="c.id">{{ c.name || c.id }} ({{ chatTypes[c.type] ?? c.type }})</option></select></label>
        <label v-else>Id chat<input v-model="place" :required="!e" placeholder="-1001234567890 atau @kanal" spellcheck="false" autocapitalize="off" />
          <small v-if="e">Kosongkan kalau chatnya tetap.</small></label>
        <label v-if="place.startsWith('-')">Id topik<input v-model="topic" inputmode="numeric" pattern="\d*" /><small>Hanya untuk grup yang memakai topik.</small></label>
      </template>
      <template v-else-if="kind === 'webhook'">
        <p v-if="guest" class="note gap">Alamat server sendiri perlu akun. Discord dan Telegram bisa langsung dicoba.</p>
        <label>Alamat<input v-model="url" type="url" required :disabled="guest" placeholder="https://contoh.id/webhook" spellcheck="false" />
          <small v-if="e">Kalau alamatnya berubah, kiriman ditahan sampai alamat baru diverifikasi.</small></label>
      </template>
      <label v-else-if="!e">Perilaku<select v-model="mode"><option v-for="([t, d], k) in modes" :key="k" :value="k">{{ t }}: {{ d }}</option></select>
        <small>Penerima milik Sampai untuk memeriksa pengulangan sebelum memakai servermu.</small></label>

      <label>Nama<input v-model="description" required maxlength="80" placeholder="Channel tim" /></label>
      <label>Jenis pesan<textarea v-model="types" class="types" spellcheck="false" placeholder="github.push&#10;github.pull_request.*" />
        <small>Satu per baris. Kosongkan untuk menerima semuanya.</small></label>
      <label v-if="!chat">Kiriman bersamaan<input v-model.number="concurrency" type="number" min="1" max="50" required /></label>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="main go" :disabled="busy || (kind === 'webhook' && guest)">{{ busy ? 'Menyambungkan…' : chat && !e ? 'Kirim pesan percobaan dan simpan' : 'Simpan' }}</button>
    </form>
  </Modal>
</template>
<style scoped>
.types { min-height: 74px; }
.go { margin-top: 6px; }
.error, .gap { margin-bottom: 12px; }
fieldset { border: 0; padding: 0; margin: 0 0 16px; }
legend { font-weight: 600; padding: 0 0 6px; }
.kinds { display: grid; grid-template-columns: repeat(4, auto); border: 2px solid var(--ink); border-radius: 5px; overflow: hidden; }
.kinds label { margin: 0; padding: 8px 10px; text-align: center; cursor: pointer; position: relative; white-space: nowrap; }
.kinds label + label { border-left: 2px solid var(--ink); }
.kinds .on { background: var(--ink); color: #fff; }
.kinds input { position: absolute; inset: 0; opacity: 0; margin: 0; cursor: pointer; }
.kinds label:focus-within { outline: 3px solid #2a62ff; outline-offset: -3px; }
.find { margin: -4px 0 14px; display: grid; gap: 8px; justify-items: start; }
@media (max-width: 480px) {
  .kinds { grid-template-columns: 1fr 1fr; }
  .kinds label:nth-child(3) { border-left: 0; }
  .kinds label:nth-child(n + 3) { border-top: 2px solid var(--ink); }
}
</style>
