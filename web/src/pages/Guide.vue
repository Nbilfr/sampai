<script setup lang="ts">
import { attemptTimes } from '../schedule'
import { span } from '../format'
import { session } from '../session'

const origin = location.origin
const send = `curl -X POST ${origin}/v1/messages \\
  -H "Authorization: Bearer smp_…" \\
  -H "Content-Type: application/json" \\
  -H "Idempotency-Key: deploy-184" \\
  -d '{"type":"deploy.selesai","data":{"versi":"1.4.2","lingkungan":"produksi"}}'`
const receive = `import { createHmac, timingSafeEqual } from 'node:crypto'
import { createServer } from 'node:http'

const key = Buffer.from(process.env.WEBHOOK_SECRET.replace('whsec_', ''), 'base64')
const hmac = (k, text) => createHmac('sha256', k).update(text)
const same = (a, b) => a.length === b.length && timingSafeEqual(Buffer.from(a), Buffer.from(b))

createServer(async (req, res) => {
  // Tantangan verifikasi: jawab lewat header, jangan diproses sebagai pesan.
  const challenge = req.headers['webhook-challenge']
  if (challenge) {
    const answer = hmac(hmac(key, 'wev-v1').digest(), challenge).digest('base64')
    return res.writeHead(204, { 'webhook-challenge-response': 'v1,' + answer }).end()
  }

  const chunks = []
  for await (const c of req) chunks.push(c)
  const body = Buffer.concat(chunks)

  const id = req.headers['webhook-id']
  const time = req.headers['webhook-timestamp']
  const fresh = Math.abs(Date.now() / 1000 - Number(time)) < 300
  const expected = 'v1,' + hmac(key, \`\${id}.\${time}.\`).update(body).digest('base64')
  const signed = String(req.headers['webhook-signature']).split(' ').some((s) => same(s, expected))
  if (!fresh || !signed) return res.writeHead(401).end()

  // Simpan id. Kalau sudah pernah diproses, cukup jawab 200.
  console.log(id, JSON.parse(body))
  res.writeHead(200).end()
}).listen(3000)`
const times = attemptTimes('standar')
</script>
<template>
  <div class="page">
    <header class="row apart"><RouterLink to="/" class="brand">Sampai</RouterLink><RouterLink v-if="!session.me?.user" to="/masuk">Masuk</RouterLink></header>
    <main class="stack">
      <h1>Panduan</h1>
      <h2>GitHub ke chat</h2>
      <p>Buka <b>Sumber</b> di dasbor dan pasang alamat serta rahasianya di repo GitHub. Lalu buka <b>Tujuan</b> dan tambahkan channel Discord atau chat Telegram. Sampai mengirim satu pesan percobaan sebelum menyimpannya, jadi kamu langsung tahu kalau tokennya salah.</p>
      <p>Jenis pesannya mengikuti nama event GitHub: <code>github.push</code>, <code>github.pull_request.opened</code>, <code>github.workflow_run.completed</code>, dan seterusnya. Tulis <code>github.pull_request.*</code> di tujuan untuk mengambil semua tindakan dari satu event.</p>

      <h2>Mengirim pesan sendiri</h2>
      <p>Buat kunci di halaman Kunci API, lalu kirim jenis dan isi pesannya. Jawaban 202 berarti pesan sudah tersimpan dan akan dikirim ke setiap tujuan yang meminta jenis itu.</p>
      <pre class="code">{{ send }}</pre>
      <p>Kalau koneksimu putus sebelum ada jawaban, kirim lagi dengan <code>Idempotency-Key</code> yang sama. Pesannya tetap tercatat satu kali. Isi yang berbeda dengan kunci yang sama ditolak dengan 409.</p>

      <h2 id="verifikasi">Menerima pesan</h2>
      <p>Bagian ini untuk tujuan berupa server. Contoh di bawah memverifikasi tanda tangan dan menjawab tantangan verifikasi alamat. Formatnya <a href="https://www.standardwebhooks.com">Standard Webhooks</a>, jadi pustaka resminya untuk bahasa lain juga bisa dipakai.</p>
      <pre class="code">{{ receive }}</pre>
      <p>Satu pesan bisa tiba lebih dari sekali, misalnya saat jawaban servermu hilang di jalan. <code>webhook-id</code> selalu sama untuk pesan yang sama, jadi pakai itu untuk mengenali pengulangan.</p>

      <h2>Arti jawaban servermu</h2>
      <div class="label scroll"><table>
        <thead><tr><th>Jawaban</th><th>Yang dilakukan Sampai</th></tr></thead>
        <tbody>
          <tr><td>200 sampai 299</td><td>Pesan dianggap sampai.</td></tr>
          <tr><td>410</td><td>Tujuan dimatikan dan tidak dikirimi lagi.</td></tr>
          <tr><td>Dengan <code>Retry-After</code></td><td>Percobaan berikutnya tidak lebih cepat dari waktu yang diminta, paling lama 24 jam.</td></tr>
          <tr><td>Selain itu, atau 15 detik tanpa jawaban</td><td>Dianggap gagal dan diulang. Pengalihan (3xx) tidak diikuti.</td></tr>
        </tbody>
      </table></div>

      <h2>Jadwal kirim ulang</h2>
      <p>Sejak pesan dikirim, percobaan dilakukan pada saat berikut. Tiap jeda ditambah acak sampai 20% supaya kiriman yang gagal bersamaan tidak kembali bersamaan.</p>
      <ol class="label"><li v-for="(t, i) in times" :key="t" class="num"><span class="soft">{{ i + 1 }}</span>{{ t === 0 ? 'langsung' : span(t) }}</li></ol>
    </main>
  </div>
</template>
<style scoped>
.page { max-width: 820px; margin: 0 auto; padding: 18px 20px 70px; }
.brand { font-weight: 800; font-stretch: 78%; font-size: 1.5rem; text-decoration: none; }
main { padding-top: 30px; }
h2 { padding-top: 20px; }
ol { display: grid; grid-template-columns: repeat(5, 1fr); overflow: hidden; }
li { padding: 9px 13px; display: grid; border-right: 1px solid var(--line); border-bottom: 1px solid var(--line); margin: 0 -1px -1px 0; }
@media (max-width: 700px) { ol { grid-template-columns: 1fr 1fr; } }
</style>
