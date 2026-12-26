<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { message, post } from '../api'
import { refresh, session } from '../session'

const props = defineProps<{ create?: boolean }>()
const route = useRoute()
const router = useRouter()
const name = ref('')
const email = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')

async function submit() {
  busy.value = true
  error.value = ''
  try {
    if (props.create) await post('/register', { name: name.value, email: email.value, password: password.value })
    else await post('/login', { email: email.value, password: password.value })
    await refresh()
    const next = typeof route.query.lanjut === 'string' ? route.query.lanjut : ''
    const first = session.me?.teams?.flatMap((t) => t.apps)[0]
    // Only paths of this site.
    await router.push(/^\/(?![/\\])/.test(next) ? next : first ? `/a/${first.id}` : '/aplikasi')
  } catch (e) {
    error.value = message(e)
  }
  busy.value = false
}
</script>
<template>
  <main class="narrow">
    <RouterLink to="/" class="back">Sampai</RouterLink>
    <form class="label pad stack" @submit.prevent="submit">
      <h1>{{ create ? 'Buat akun' : 'Masuk' }}</h1>
      <div>
        <label v-if="create">Nama<input v-model="name" autocomplete="name" required maxlength="80" /></label>
        <label>Email<input v-model="email" type="email" autocomplete="email" required /></label>
        <label>Kata sandi<input v-model="password" type="password" :autocomplete="create ? 'new-password' : 'current-password'" required :minlength="create ? 10 : undefined" maxlength="200" />
          <small v-if="create">Minimal 10 karakter.</small></label>
      </div>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button class="main" :disabled="busy">{{ create ? 'Buat akun' : 'Masuk' }}</button>
      <p v-if="create">Sudah punya akun? <RouterLink :to="{ path: '/masuk', query: route.query }">Masuk</RouterLink></p>
      <p v-else-if="session.me?.sign_up">Belum punya akun? <RouterLink :to="{ path: '/daftar', query: route.query }">Buat akun</RouterLink></p>
    </form>
  </main>
</template>
<style scoped>
.narrow { max-width: 440px; margin: 0 auto; padding: 22px 16px 40px; }
.back { display: inline-block; font-weight: 800; font-stretch: 78%; font-size: 1.5rem; text-decoration: none; margin-bottom: 26px; }
.pad { padding: 24px; }
</style>
