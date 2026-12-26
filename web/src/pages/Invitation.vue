<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { get, message, post, type Invite } from '../api'
import { refresh, session } from '../session'

const props = defineProps<{ token: string }>()
const route = useRoute()
const router = useRouter()
const invite = ref<Invite | null>(null)
const error = ref('')
onMounted(async () => {
  try {
    invite.value = await get<Invite>(`/invites/${encodeURIComponent(props.token)}`)
  } catch (e) {
    error.value = 'Undangan ini tidak berlaku lagi. Minta tautan baru ke timmu. (' + message(e) + ')'
  }
})
async function join() {
  try {
    const { team } = await post<{ team: string }>(`/invites/${encodeURIComponent(props.token)}`)
    await refresh()
    const app = session.me?.teams?.find((t) => t.id === team)?.apps[0]
    await router.push(app ? `/a/${app.id}` : '/aplikasi')
  } catch (e) {
    error.value = message(e)
  }
}
</script>
<template>
  <main class="narrow">
    <div class="label pad stack">
      <h1>Undangan tim</h1>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <template v-if="invite">
        <p>Kamu diundang ke <b>{{ invite.team }}</b> sebagai <b>{{ invite.role }}</b>.</p>
        <button v-if="session.me?.user?.email" class="main" @click="join">Gabung sebagai {{ session.me.user.name }}</button>
        <div v-else class="row">
          <RouterLink class="button main" :to="{ path: '/masuk', query: { lanjut: route.fullPath } }">Masuk dulu</RouterLink>
          <RouterLink v-if="session.me?.sign_up" class="button" :to="{ path: '/daftar', query: { lanjut: route.fullPath } }">Buat akun</RouterLink>
        </div>
      </template>
    </div>
  </main>
</template>
<style scoped>.narrow { max-width: 480px; margin: 0 auto; padding: 60px 16px; }</style>
