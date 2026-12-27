import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import Root from './Root.vue'
import Front from './pages/Front.vue'
import { refresh, session } from './session'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  scrollBehavior: (to, from, saved) => saved ?? (to.path === from.path ? undefined : { top: 0 }),
  routes: [
    { path: '/', component: Front },
    { path: '/masuk', component: () => import('./pages/SignIn.vue'), meta: { title: 'Masuk' } },
    { path: '/daftar', component: () => import('./pages/SignIn.vue'), props: { create: true }, meta: { title: 'Buat akun' } },
    { path: '/undangan/:token', component: () => import('./pages/Invitation.vue'), props: true, meta: { title: 'Undangan' } },
    { path: '/panduan', component: () => import('./pages/Guide.vue'), meta: { title: 'Panduan' } },
    { path: '/aplikasi', component: () => import('./pages/NewApp.vue'), meta: { title: 'Aplikasi', auth: true } },
    {
      path: '/a/:app',
      component: () => import('./pages/Shell.vue'),
      props: true,
      meta: { auth: true },
      children: [
        { path: '', component: () => import('./pages/Overview.vue'), meta: { title: 'Ringkasan' } },
        { path: 'pesan', component: () => import('./pages/Messages.vue'), meta: { title: 'Pesan' } },
        { path: 'pesan/:id', component: () => import('./pages/Message.vue'), props: true, meta: { title: 'Pesan' } },
        { path: 'sumber', component: () => import('./pages/Source.vue'), meta: { title: 'Sumber' } },
        { path: 'tujuan', component: () => import('./pages/Endpoints.vue'), meta: { title: 'Tujuan' } },
        { path: 'tujuan/:id', component: () => import('./pages/Endpoint.vue'), props: true, meta: { title: 'Tujuan' } },
        { path: 'kunci', component: () => import('./pages/Keys.vue'), meta: { title: 'Kunci API' } },
        { path: 'tim', component: () => import('./pages/TeamPage.vue'), meta: { title: 'Tim' } },
      ],
    },
    { path: '/:rest(.*)', component: () => import('./pages/Missing.vue'), meta: { title: 'Tidak ditemukan' } },
  ],
})

router.beforeEach(async (to) => {
  if (!session.me) await refresh().catch(() => undefined)
  if (to.meta.auth && !session.me?.user) return { path: '/masuk', query: { lanjut: to.fullPath } }
})
router.afterEach((to) => {
  document.title = to.meta.title ? `${to.meta.title} | Sampai` : 'Sampai: event GitHub ke Discord dan Telegram, tanpa yang hilang'
})

createApp(Root).use(router).mount('#app')
