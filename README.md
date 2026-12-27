# Sampai

Layanan pengirim webhook. Aplikasimu cukup menyerahkan pesan satu kali. Sampai mengirimnya ke setiap server tujuan, mengulangnya selama tiga hari kalau gagal, dan mencatat semua percobaan.

**Coba: https://sampai-nine.vercel.app** (pilih "Coba tanpa daftar")

![Ringkasan kiriman per tujuan](docs/ringkasan.webp)

Backend ditulis dengan Go, dasbornya dengan Vue 3 dan TypeScript, antreannya di PostgreSQL. Hasil akhirnya satu berkas biner yang sudah memuat dasbor.

## Menjalankan

Dengan Docker:

```
echo "MASTER_KEY=$(openssl rand -base64 32)" > .env
docker compose up --build --scale kirim=2
```

Tanpa Docker, perlu Go 1.26 dan Node.js 24. Perintah ini mengunduh PostgreSQL ke folder `.data`:

```
npm --prefix web ci && npm --prefix web run build
go run ./cmd/dev
```

Buka http://localhost:8080 lalu pilih "Coba tanpa daftar". Tim tamu berisi tiga penerima uji, salah satunya sengaja rusak.

`go test ./...` menjalankan semua tes, termasuk tes dengan PostgreSQL sungguhan. `npm --prefix web test` menguji hitungan jadwal di dasbor.

## Cara kerjanya

**Menerima.** `POST /v1/messages` menyimpan pesan dan daftar kirimannya dalam satu transaksi, baru menjawab 202. Permintaan ulang dengan `Idempotency-Key` yang sama mendapat pesan yang sama.

**Membagi kerja.** Pekerja mengambil kiriman dengan `for no key update skip locked` dan memegangnya dengan sewa 45 detik. Baris tujuan dikunci lebih dulu, jadi batas kiriman bersamaan berlaku untuk semua pekerja sekaligus. Kalau pekerja mati, sewanya habis dan pekerja lain melanjutkan. `TestKilledWorkerLosesNothing` mematikan proses pekerja secara paksa di tengah 200 pesan dan memeriksa bahwa semuanya tetap tiba.

**Mengulang.** Sepuluh percobaan mengikuti jadwal Standard Webhooks, dari 5 detik sampai 24 jam, ditambah acak sampai 20%. `Retry-After` dihormati.

**Menahan.** Lima kegagalan beruntun menghentikan kiriman ke tujuan itu. Setelah jeda, satu pesan dikirim untuk memeriksa. Jedanya berlipat dua selama pemeriksaan gagal. Tujuan yang menjawab 410, atau gagal terus selama lima hari, dimatikan.

**Mengamankan.** Permintaan ditandatangani dengan HMAC-SHA256, dan alamat baru harus menjawab tantangan sebelum dikirimi. Alamat IP diperiksa saat koneksi dibuka, sehingga tujuan tidak bisa diarahkan ke jaringan internal lewat DNS. Rahasia disimpan terenkripsi (AES-256-GCM), kata sandi dengan Argon2id.

**Tim.** Empat peran: pembaca, pengembang, pengelola, pemilik. Undangan memakai tautan sekali pakai, dan tindakan penting tercatat di riwayat tim.

## Kecepatan

Di satu laptop (16 utas, PostgreSQL di mesin yang sama): 2.700 pesan disimpan per detik, 2.200 kiriman per detik ke satu tujuan lokal dengan 50 koneksi bersamaan. Ukur sendiri dengan `UKUR=1 go test -run Throughput -v ./test`.

Awalnya hanya 300 kiriman per detik, karena setiap kiriman yang berhasil mengunci baris tujuannya sampai commit dan `NOTIFY` membuat semua commit mengantre. Sekarang keberhasilan dicatat tanpa kunci itu, dan pemberitahuan ke dasbor digabung di luar transaksi.

## Batasnya

- Satu pesan bisa tiba lebih dari sekali. Penerima perlu mengenali `webhook-id` yang berulang.
- Urutan tiba tidak dijamin.
- Satu aplikasi dibatasi 100 pesan per detik. Batas ini dihitung di memori tiap proses, bukan bersama.
- Demonya berjalan di container Vercel yang berhenti kalau lima menit tidak ada pengunjung. Kiriman yang menunggu dilanjutkan saat ada yang membuka lagi.
- Belum ada email: alamat pendaftar tidak diverifikasi, kata sandi tidak bisa diatur ulang sendiri, dan tujuan yang mati hanya terlihat di dasbor.
- Pesan dihapus setelah 14 hari (`KEEP_DAYS`).
- `MASTER_KEY` belum bisa diganti tanpa membuat ulang rahasia semua tujuan.

## Pemantauan

Situs demo mengirim jejak permintaannya ke [Telusur](https://telusur-ivory.vercel.app), dan siapa pun bisa melihatnya di sana. Isinya hanya metode, pola rute, status, durasi, dan nama kueri seperti `SELECT messages`. Alamat IP, isi pesan, alamat tujuan, dan id tidak ikut. Pengiriman webhook oleh pekerja tidak direkam. Kodenya di [`internal/trace`](internal/trace/trace.go).

Salinan yang kamu jalankan sendiri tidak mengirim apa pun, kecuali `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` diisi alamat penerima OpenTelemetry yang menerima OTLP/JSON. Kuncinya di `OTEL_EXPORTER_OTLP_TRACES_HEADERS`.

## Pengaturan

| Variabel | Bawaan | |
| --- | --- | --- |
| `DATABASE_URL` | wajib | Alamat langsung, bukan lewat PgBouncer, karena memakai `LISTEN`. `DATABASE_URL_UNPOOLED` dari Neon didahulukan kalau ada |
| `MASTER_KEY` | wajib | 32 byte acak dalam base64, bisa dibuat dengan `sampai key`. Kunci heksadesimal minimal 16 byte juga diterima |
| `PUBLIC_URL` | `http://localhost:8080` | Alamat yang dilihat orang luar |
| `TRUSTED_PROXIES` | 0 | Jumlah proksi di depan layanan |
| `SLOTS`, `MAX_CONNS` | 64, 12 | Kiriman bersamaan dan koneksi basis data per proses |
| `GUESTS`, `SIGN_UP` | true | Mode tamu dan pendaftaran |
| `ALLOW_PRIVATE_TARGETS` | false | Izinkan tujuan di jaringan internal |

`sampai serve` menjalankan API saja dan `sampai worker` pengirim saja.

## Rujukan

- [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md)
- [SELECT, klausa penguncian](https://www.postgresql.org/docs/17/sql-select.html#SQL-FOR-UPDATE-SHARE), PostgreSQL
- [Exponential Backoff and Jitter](https://aws.amazon.com/blogs/architecture/exponential-backoff-and-jitter/), AWS
