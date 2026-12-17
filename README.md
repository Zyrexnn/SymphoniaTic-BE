# SymphoniaTic Backend REST API

![Go Version](https://img.shields.io/badge/Go-1.25.6-00ADD8?style=flat-square&logo=go&logoColor=white)
![Fiber](https://img.shields.io/badge/Fiber-v2-00ACD7?style=flat-square)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?style=flat-square&logo=postgresql&logoColor=white)
![Midtrans](https://img.shields.io/badge/Payment-Midtrans%20Snap%20%26%20Core-002D72?style=flat-square)
![CI](https://img.shields.io/badge/CI-GitHub%20Actions-2088FF?style=flat-square&logo=githubactions&logoColor=white)

Backend REST API resmi untuk **SymphoniaTic**, platform reservasi tiket konser musik klasik, orkestra simfoni, balet, dan resital. Dibangun menggunakan **Go + Fiber v2** dengan **PostgreSQL 16 (native `database/sql`)**, integrasi **Midtrans Snap & Core API**, sistem **RBAC 3-level** (`SUPER_ADMIN`, `ADMIN`, `PETUGAS`), penguncian baris transaksi (`SELECT ... FOR UPDATE`), serta worker pool email transaksional asinkron.

---

## Daftar Isi

- [Ringkasan Layanan & Port](#ringkasan-layanan--port)
- [Arsitektur & Pola Desain](#arsitektur--pola-desain)
- [Memulai di Lingkungan Lokal](#memulai-di-lingkungan-lokal)
- [Variabel Lingkungan (`.env`)](#variabel-lingkungan-env)
- [Alur Siklus Hidup Pesanan & Pembayaran](#alur-siklus-hidup-pesanan--pembayaran)
- [Referensi Endpoint API (`/api/v1`)](#referensi-endpoint-api-apiv1)
- [Keamanan, Rate Limiting & RBAC](#keamanan-rate-limiting--rbac)
- [Skema Database PostgreSQL](#skema-database-postgresql)
- [Pengujian & Pipeline CI/CD](#pengujian--pipeline-cicd)

---

## Ringkasan Layanan & Port

| Layanan | Teknologi / Alamat | Keterangan |
| :--- | :--- | :--- |
| **REST API Server** | `http://localhost:8082/api/v1` | Prefix seluruh endpoint REST API |
| **Swagger / OpenAPI** | `http://localhost:8082/swagger/` | Dokumentasi interaktif OpenAPI |
| **Database** | PostgreSQL 16 (`localhost:5432`) | Native `database/sql` + `lib/pq` (tanpa ORM) |
| **Mailpit Webmail** | `http://localhost:8025` | Inspeksi OTP, E-Ticket, pengingat, & broadcast |
| **Mailpit SMTP** | `localhost:1025` | Relay SMTP lokal untuk pengembangan & staging |
| **Static Uploads** | `http://localhost:8082/uploads` | Aset poster konser yang diunggah admin (`.jpg`, `.jpeg`, `.png`, `.webp`, maks 5 MB) |

---

## Arsitektur & Pola Desain

Backend mengadopsi pemisahan lapisan **Controller → Repository → Database** berbasis interface dan native SQL:

```text
be/
├── cmd/server/
│   ├── main.go                 # Entrypoint, wiring DI, CORS, rate limiter, router, sweeper & graceful shutdown
│   └── main_test.go            # Pengujian segregasi otorisasi RBAC & rate limiter
├── config/
│   ├── config.go               # Loader konfigurasi terpusat (.env + validasi startup)
│   ├── config_test.go          # Pengujian parsing konfigurasi
│   ├── runtime_policy.go       # Helper kebijakan waktu, TTL OTP/JWT, & batas tiket dinamis
│   └── runtime_policy_test.go  # Pengujian nilai default, override env, & fallback invalid
├── controllers/                # HTTP handlers per domain (validasi input, auth context, APIResponse)
│   ├── admin_controller.go     # AdminLogin, GetAdminMe, GetAdminDashboardMetrics, UploadImage
│   ├── auth.go                 # Registrasi OTP, login password/OTP, lupa password, /auth/me
│   ├── user.go                 # Riwayat order user, profil, rekening refund default, opt-out promo, ubah password
│   ├── event_controller.go     # Katalog konser, kursi, cancel & reschedule konser (broadcast otomatis)
│   ├── category_controller.go  # CRUD kategori tiket & sinkronisasi kuota
│   ├── order_controller.go     # CreateOrder (Snap), CancelOrder, ResendETicket, UpdateAttendeeNames, Admin Orders
│   ├── payment_controller.go   # Webhook Midtrans, SyncOrderPaymentStatus, SimulateSandboxPayment
│   ├── refund_controller.go    # Refund OTP publik, Direct User Refund, WithdrawRefund, Admin Review & Batch Refund
│   ├── ticket_controller.go    # Lookup tiket publik, CheckInTicket (multi-seat), RevertCheckIn, AttendanceSummary
│   ├── promo_controller.go     # Promo aktif publik, validasi diskon, & CRUD promo admin
│   ├── broadcast_controller.go # Email broadcast massal, retry gagal, & unsubscribe promo
│   ├── staff_controller.go     # Manajemen staf RBAC & AuditTrailMiddleware
│   ├── security_controller.go  # Pencarian audit log & manajemen IP blocklist
│   └── default.go              # Utilitas fallback respons
├── database/                   # Connection pool PostgreSQL, initSchema(), & seed awal
├── docs/                       # Artefak OpenAPI / Swagger tergenerasi (`swag init`)
├── middleware/                 # RequireUserAuth, RequireAdminAuth(roles...), IPBlocklistManager
├── models/                     # Struct request, entity database, & APIResponse envelope
├── repositories/               # Interface & implementasi native SQL + repository_mock.go
├── services/                   # Midtrans client, bounded email worker pool, templates HTML (embed.FS), scheduler
├── uploads/                    # Direktori penyimpanan gambar unggahan admin
├── utils/                      # JWT user/admin, bcrypt hashing, generator kursi aula, parser tanggal Indonesia
├── setup.sql                   # Skema DDL PostgreSQL & seed data awal
├── Dockerfile                  # Build container multi-stage (golang:alpine -> alpine:latest, port 8082)
├── Makefile                    # Otomasi test, build, run, tidy (Linux/macOS)
└── build.ps1                   # Otomasi test, build, run, tidy (Windows PowerShell)
```

### Karakteristik Teknis Utama
- **Concurrency-Safe Ticket War (`SELECT ... FOR UPDATE`)**: Pemesanan, pembatalan, *expiry sweeper*, dan *check-in* mengunci baris terkait di PostgreSQL sehingga mencegah *overselling* kuota maupun kursi ganda.
- **Integrasi Midtrans Snap & Core API**: Pembuatan token Snap, verifikasi *signature SHA-512* pada webhook notifikasi, sinkronisasi manual status transaksi, serta `CancelTransaction` dan `ExpireTransaction` ke Midtrans Core API.
- **Background Schedulers**:
  - `StartEventCompletionScheduler` (interval 15 menit): Menandai konser yang telah selesai menjadi `COMPLETED` secara berkala.
  - `startPendingOrderExpirySweeper` (interval 1 menit): Melepaskan kursi, kuota tiket, dan kuota promo untuk pesanan `PENDING_PAYMENT` yang melewati `payment_expired_at` sekaligus memanggil Midtrans Expire API.
- **Bounded Email Worker Pool**: Antrean email berpenyangga (kapasitas 200 job, 5 worker) dengan fallback non-blocking dan 5 template HTML ter-embed (`auth_otp.html`, `eticket.html`, `refund_otp.html`, `refund_status.html`, `reminder.html`). Lampiran QR E-Ticket dibuat sebagai gambar PNG base64 melalui `go-qrcode`.
- **Graceful Shutdown**: Menangani `SIGINT`/`SIGTERM` untuk menghentikan scheduler, menutup server Fiber, menguras antrean email, dan menutup pool database (`MaxOpenConns=25`, `MaxIdleConns=25`).

---

## Memulai di Lingkungan Lokal

### 1. Jalankan PostgreSQL & Mailpit (Docker)
Dari root monorepo (`SymphoniaTic/`):
```bash
docker compose up -d db mailpit
```

### 2. Konfigurasi `.env`
Salin template konfigurasi lalu sesuaikan bila perlu:
```bash
cd be
cp .env.example .env
```

### 3. Jalankan Server
```bash
go run ./cmd/server
```
Schema database (15 tabel) dan seed data awal (3 konser, 9 kategori tiket, promo `SYMPHONIA10` & `HARMONY50K`, kursi aula, serta akun staf awal) otomatis diinisialisasi saat boot melalui `database.initSchema()`. Untuk eksekusi manual skema SQL:
```bash
psql -h localhost -U symphoniatic -d symphoniatic_db -f setup.sql
```

### 4. Opsional: Seed Data Sample Dev & Mobile Testing
Untuk mengisi data pengujian lokal yang idempoten (2 akun member terverifikasi `tester1@symphoniatic.id` & `tester2@symphoniatic.id` dengan password `Tester123!`, konser hari ini & H+14, kursi tersinkron, serta sample order `SYM-DEVPND`, `SYM-DEVQR1`, `SYM-DEVQR2`, `SYM-DEVREF`):
```bash
docker compose exec -T db psql -U symphoniatic -d symphoniatic_db < seed_dev.sql
```

### Build Script & Docker
- **Linux / macOS (`Makefile`)**: `make test`, `make test-race`, `make build`, `make run`, `make tidy`, `make clean`
- **Windows (`build.ps1`)**: `.\build.ps1 test`, `.\build.ps1 test-race`, `.\build.ps1 build`, `.\build.ps1 run`
- **Regenerasi Swagger**: `swag init -g cmd/server/main.go -o docs`
- **Docker**: `docker build -t symphoniatic-be .` (mengekspos port `8082`)

---

## Variabel Lingkungan (`.env`)

| Variabel | Default (`.env.example`) | Keterangan |
| :--- | :--- | :--- |
| `PORT` | `8082` | Port HTTP server REST API |
| `FRONTEND_BASE_URL` | `http://localhost:4321` | Base URL frontend untuk tautan absolut pada email (`/refund`, `/unsubscribe`) |
| `API_BASE_URL` | `http://localhost:8082` *(opsional)* | Base URL backend untuk membentuk URL `/uploads/...` saat admin mengunggah gambar |
| `APP_ENV` | *(opsional, mis. `production`)* | Penanda lingkungan aplikasi untuk logika keamanan & check-in |
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `DB_SSLMODE` | `localhost`, `5432`, `symphoniatic`, `symphoniatic_secret`, `symphoniatic_db`, `disable` | Kredensial koneksi PostgreSQL |
| `CORS_ORIGIN` | `http://localhost:4321,http://localhost:3000` | Tercantum di `.env.example` (catatan: `main.go` saat ini menggunakan `AllowOriginsFunc` untuk `localhost` & `127.0.0.1`) |
| `JWT_SECRET` | *(Wajib diisi)* | Secret key penandatanganan token JWT user & staf (startup gagal jika kosong) |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_SENDER_EMAIL`, `SMTP_SENDER_NAME` | `localhost`, `1025`, `noreply@symphoniatic.com`, `SymphoniaTic E-Ticket System` | Konfigurasi relay SMTP (Mailpit pada lokal/staging) |
| `SUPER_ADMIN_USERNAME` / `SUPER_ADMIN_PASSWORD` | `superadmin` / `123` | Akun seed awal Super Admin (hanya untuk seed awal lokal) |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | `admin` / `123` | Akun seed awal Admin Operasional |
| `PETUGAS_USERNAME` / `PETUGAS_PASSWORD` | `petugas` / `123` | Akun seed awal Petugas Gate |
| `ALLOW_FUTURE_CHECKIN` | `false` | Set `true` khusus uji coba scan tiket konser masa depan |
| `MIDTRANS_IS_PRODUCTION` | `false` | `false` untuk Sandbox, `true` untuk Production (menonaktifkan `/sandbox-simulate`) |
| `MIDTRANS_SERVER_KEY`, `MIDTRANS_CLIENT_KEY`, `MIDTRANS_SIGNATURE_SECRET_KEY` | *(kosong)* | Kredensial Midtrans Snap & verifikasi webhook |
| `MIDTRANS_EXPIRY_MINUTES` | `15` | Batas waktu pembayaran transaksi `PENDING_PAYMENT` (menit) |
| `ALLOW_SANDBOX_SIMULATION` | `false` | Set `true` (bersama `PUBLIC_ALLOW_SANDBOX_SIMULATION=true` di FE) saat non-produksi untuk mengaktifkan endpoint simulasi lokal |
| `EVENT_COMPLETION_GRACE_HOURS` | `6` | Grace period (jam) setelah jam mulai konser sebelum check-in ditolak dan scheduler menandai `COMPLETED` |
| `REFUND_CUTOFF_HOURS` | `24` | Batas minimal (jam) sebelum konser untuk pengajuan refund normal |
| `AUTH_OTP_TTL_MINUTES` / `REFUND_OTP_TTL_MINUTES` / `RESET_TOKEN_TTL_MINUTES` | `5` / `10` / `15` | Masa berlaku OTP autentikasi, OTP refund, dan token reset password (menit) |
| `JWT_EXPIRY_HOURS` | `24` | Masa berlaku JWT sesi pengguna (jam) |
| `MAX_TICKETS_PER_ORDER` / `MAX_GUEST_TICKETS_PER_ORDER` | `4` / `2` | Batas maksimal tiket per pesanan untuk member login dan guest |

---

## Integrasi Aplikasi Mobile

Server Go mendengarkan pada `0.0.0.0:8082` sehingga klien mobile dapat terhubung langsung ke `/api/v1`:
- **Android Emulator**: `http://10.0.2.2:8082/api/v1`
- **iOS Simulator**: `http://localhost:8082/api/v1`
- **Perangkat Fisik (Wi-Fi/LAN sama)**: `http://<IP_LAN_HOST>:8082/api/v1`

Pastikan setiap request terautentikasi menyertakan header `Authorization: Bearer <jwt_token>`. Untuk pengujian pembayaran Midtrans Snap dari perangkat lokal/emulator, gunakan `snapRedirectUrl` dari respons `POST /api/v1/orders` lalu panggil `POST /api/v1/orders/:orderCode/sync-payment` (atau `/sandbox-simulate` saat mode simulasi aktif) untuk menyinkronkan status ke `ISSUED`.

---

## Alur Siklus Hidup Pesanan & Pembayaran

1. **Checkout (`POST /api/v1/orders`, Snap-First)**:
   - Mengunci kategori tiket, kursi, dan promo di PostgreSQL. Pembeli tidak memilih metode bayar di form; backend menetapkan `payment_method = MIDTRANS_SNAP` (atau `FREE` bila total Rp0 setelah promo).
   - Untuk total > 0, menghasilkan order berstatus `PENDING_PAYMENT` dan meminta token Snap ke Midtrans tanpa membatasi `enabled_payments`. Jika Snap gagal, kompensasi `FailPendingOrder` langsung melepaskan seluruh inventori.
2. **Penyelesaian atau Pembatalan Pembayaran**:
   - **Lunas (Webhook / Polling Sync / Simulasi Opsional)**: Frontend melakukan polling otomatis (`POST /api/v1/orders/:orderCode/sync-payment`) tiap 5 detik (dengan backoff hingga 30 detik) karena webhook Midtrans tidak dapat menembus `localhost`. Saat lunas, `ProcessMidtransPaymentUpdate` memperbarui `payment_method` sesuai kanal asli dari Midtrans, membersihkan `payment_account` bila bukan e-wallet, mengubah status menjadi `ISSUED`, dan mengirim email E-Ticket.
   - **Dua Mode Pengujian Lokal**:
     - **Mode Riil (Default)**: `ALLOW_SANDBOX_SIMULATION=false` dan `PUBLIC_ALLOW_SANDBOX_SIMULATION=false`. Endpoint `/sandbox-simulate` mengembalikan `403`, dan pembayaran diuji langsung memakai simulator/akun sandbox Midtrans.
     - **Mode Pintas (Opsional)**: Set kedua flag menjadi `true` saat `MIDTRANS_IS_PRODUCTION=false` dan restart BE + FE untuk mengaktifkan simulasi lokal `settlement` / `expire` / `cancel`. Keduanya selalu nonaktif saat `MIDTRANS_IS_PRODUCTION=true`.
   - **Dibatalkan User/Guest (`POST /api/v1/orders/:orderCode/cancel` atau `/user/orders/:orderCode/cancel`)**: Memverifikasi kepemilikan (JWT `user_id` untuk akun terdaftar; email pemesan untuk pesanan guest), memanggil Midtrans Cancel API, mengubah status menjadi `CANCELLED`, dan mengembalikan kuota tiket, kursi, serta promo.
   - **Kedaluwarsa (`ExpireStalePendingOrderCodes`)**: Sweeper periodik mengubah status menjadi `EXPIRED`, memanggil Midtrans Expire API, dan melepaskan inventori.
3. **Gate Check-In & Undo Check-In**:
   - `POST /api/v1/admin/tickets/checkin` memvalidasi konser aktif, jadwal Open Gate, dan mendukung *per-seat check-in* untuk tiket jamak.
   - `POST /api/v1/admin/tickets/undo-checkin` mengembalikan status `CHECKED_IN` menjadi `ISSUED` bila terjadi kesalahan pindai petugas.
4. **Refund & Penarikan Pengajuan**:
   - Pengajuan refund (via OTP publik `/refunds/submit` atau 1-klik member `/user/orders/:orderCode/refund`) mengubah order menjadi `REFUND_REQUESTED`.
   - User dapat menarik kembali pengajuan selama masih `PENDING` (`WithdrawRefund`) sehingga tiket kembali `ISSUED`.
   - Saat admin menyetujui (`APPROVED` / `COMPLETED`) atau menjalankan *Batch Refund* konser batal, kuota kategori, kursi, dan kuota/riwayat pemakaian promo ikut dikembalikan.

---

## Referensi Endpoint API (`/api/v1`)

Seluruh respons dibungkus format standar `{ "success": boolean, "message": string, "data": any, "error"?: string }`.

### 1. Publik & Transaksi
| Method | Endpoint | Rate Limit | Keterangan |
| :--- | :--- | :--- | :--- |
| `GET` | `/events` | - | Daftar seluruh konser & kategori tiket |
| `GET` | `/events/:id` | - | Detail konser berdasarkan ID |
| `GET` | `/events/:id/seats` | - | Denah & status ketersediaan kursi per konser |
| `POST` | `/orders` | `15/menit` | Buat pesanan baru & inisiasi Midtrans Snap |
| `POST` | `/orders/:orderCode/cancel` | `30/menit` | Batalkan pesanan `PENDING_PAYMENT` (JWT user atau email guest) |
| `POST` | `/orders/:orderCode/sync-payment` | `30/menit` | Sinkronisasi status pembayaran langsung ke Midtrans |
| `POST` | `/orders/:orderCode/sandbox-simulate` | `30/menit` | Simulasi `settlement` / `expire` / `cancel` (Non-Production Only) |
| `POST` | `/payments/midtrans/notification` | `60/menit` | Webhook notifikasi Midtrans (verifikasi signature SHA-512) |
| `GET` | `/promos/active` | `30/menit` | Daftar kode promo yang sedang aktif |
| `POST` | `/promos/validate` | `30/menit` | Validasi kode promo & kalkulasi potongan harga |
| `GET` | `/tickets/lookup?code=...` | `30/menit` | Lookup status & detail tiket berdasarkan kode order |
| `POST` | `/refunds/request-otp` | `10/menit` | Kirim OTP verifikasi refund ke email pemesan |
| `POST` | `/refunds/submit` | `10/menit` | Ajukan refund publik dengan verifikasi OTP |
| `POST` | `/refunds/status` | `30/menit` | Cek progres status pengajuan refund |
| `POST` | `/refunds/:orderCode/withdraw` | `10/menit` | Batalkan pengajuan refund `PENDING` oleh pemohon |
| `GET` / `POST` | `/unsubscribe` | - | Berhenti berlangganan email promo (`token`) |

### 2. Autentikasi (`/api/v1/auth`)
| Method | Endpoint | Auth / Rate Limit | Keterangan |
| :--- | :--- | :--- | :--- |
| `POST` | `/auth/register/request-otp` | Public (`10/menit`) | Kirim OTP registrasi akun baru |
| `POST` | `/auth/register/verify-otp` | Public (`10/menit`) | Verifikasi OTP & selesaikan registrasi |
| `POST` | `/auth/login/password` | Public (`10/menit`) | Login menggunakan email & kata sandi |
| `POST` | `/auth/login/request-otp` | Public (`10/menit`) | Kirim OTP login ke email terdaftar |
| `POST` | `/auth/login/verify-otp` | Public (`10/menit`) | Verifikasi OTP & terbitkan JWT user |
| `POST` | `/auth/forgot-password/request-otp` | Public (`10/menit`) | Kirim OTP reset kata sandi |
| `POST` | `/auth/forgot-password/verify-otp` | Public (`10/menit`) | Verifikasi OTP reset kata sandi |
| `POST` | `/auth/forgot-password/reset` | Public (`10/menit`) | Tetapkan kata sandi baru |
| `GET` | `/auth/me` | Bearer User | Ambil profil akun user yang sedang login |

### 3. Akun User Terautentikasi (`/api/v1/user`)
Seluruh endpoint di grup ini mewajibkan `Authorization: Bearer <user_jwt>`.

| Method | Endpoint | Keterangan |
| :--- | :--- | :--- |
| `GET` | `/user/orders` | Daftar riwayat pesanan milik user |
| `GET` | `/user/orders/:orderCode` | Detail pesanan milik user |
| `POST` | `/user/orders/:orderCode/cancel` | Batalkan pesanan `PENDING_PAYMENT` milik user |
| `POST` | `/user/orders/:orderCode/resend-eticket` | Kirim ulang email E-Ticket (untuk order lunas/aktif) |
| `PATCH` | `/user/orders/:orderCode/attendees` | Perbarui nama pemegang tiket sebelum check-in |
| `POST` | `/user/orders/:orderCode/refund` | Ajukan refund langsung 1-klik dari dashboard |
| `POST` | `/user/orders/:orderCode/refund/withdraw` | Tarik kembali pengajuan refund `PENDING` |
| `GET` | `/user/refunds` | Riwayat pengajuan refund milik user |
| `GET` | `/user/dashboard-summary` | Metrik ringkasan tiket & transaksi akun |
| `PUT` | `/user/profile` | Perbarui profil, rekening refund default, & opt-out promo |
| `POST` | `/user/change-password` | Ubah kata sandi akun |

### 4. Portal Operasional (`/api/v1/admin`)
Seluruh endpoint di grup `/admin` (kecuali `/admin/login`) tercatat oleh `AuditTrailMiddleware`. Peran `SUPER_ADMIN` otomatis memiliki akses ke seluruh endpoint yang mengizinkan `ADMIN` maupun `PETUGAS`.

| Role Minimum | Method & Endpoint | Keterangan |
| :--- | :--- | :--- |
| **Public** | `POST /admin/login` (`10/menit`) | Login staf & penerbitan JWT staf |
| **`ADMIN`, `PETUGAS`** | `GET /admin/me` | Profil & peran staf yang sedang login |
| **`ADMIN`, `PETUGAS`** | `GET /admin/orders` | Daftar pesanan (pencarian lapangan & rekonsiliasi) |
| **`ADMIN`, `PETUGAS`** | `POST /admin/tickets/checkin` | Check-in tiket (mendukung per-seat & bypass uji coba) |
| **`ADMIN`, `PETUGAS`** | `POST /admin/tickets/undo-checkin` | Batalkan status check-in menjadi `ISSUED` |
| **`ADMIN`, `PETUGAS`** | `GET /admin/tickets/attendance-summary` | Ringkasan kehadiran penonton per konser |
| **`ADMIN`** | `GET /admin/dashboard` | Metrik pendapatan, tiket terjual, kuota, & timeline bulanan |
| **`ADMIN`** | `POST /admin/upload` | Unggah poster konser ke `/uploads` (maks 5 MB) |
| **`ADMIN`** | `POST /admin/events`, `PUT /admin/events/:id`, `DELETE /admin/events/:id` | CRUD konser |
| **`ADMIN`** | `PATCH /admin/events/:id/toggle-close`, `POST /admin/events/:id/cancel`, `POST /admin/events/:id/reschedule`, `POST /admin/events/:id/batch-refund` | Tutup penjualan, batalkan, jadwalkan ulang, & batch refund konser |
| **`ADMIN`** | `POST /admin/events/:id/categories`, `PUT /admin/categories/:id`, `DELETE /admin/categories/:id` | CRUD kategori tiket |
| **`ADMIN`** | `PATCH /admin/orders/:id/status` | Perbarui status order secara aman |
| **`ADMIN`** | `GET /admin/refunds`, `PATCH /admin/refunds/:id/status` | Daftar & proses persetujuan/penolakan refund |
| **`ADMIN`** | `GET /admin/promos`, `POST /admin/promos`, `PUT /admin/promos/:id`, `PATCH /admin/promos/:id/toggle-active`, `DELETE /admin/promos/:id` | Manajemen kode promo |
| **`ADMIN`** | `GET /admin/broadcasts`, `POST /admin/broadcasts`, `GET /admin/broadcasts/:id/recipients`, `POST /admin/broadcasts/:id/retry` | Broadcast email massal & retry penerima gagal |
| **`SUPER_ADMIN`** | `GET /admin/staff`, `POST /admin/staff`, `PUT /admin/staff/:id`, `PATCH /admin/staff/:id/status`, `POST /admin/staff/:id/reset-password`, `DELETE /admin/staff/:id` | Manajemen akun staf RBAC |
| **`SUPER_ADMIN`** | `GET /admin/audit-logs`, `GET /admin/audit-logs/search` | Penelusuran & filter log audit |
| **`SUPER_ADMIN`** | `GET /admin/security/blocked-ips`, `POST /admin/security/blocked-ips`, `DELETE /admin/security/blocked-ips/:id` | Daftar & kelola blokir alamat IP |

---

## Keamanan, Rate Limiting & RBAC

- **Rate Limiting**: Pembatasan request per IP untuk registrasi/login/lupa password/refund/admin login (`10/menit`), pembuatan order (`15/menit`), lookup/sync/promo (`30/menit`), dan webhook Midtrans (`60/menit`).
- **IP Blocklist & Security Audit Middleware**: Mencatat percobaan `401`/`403` dan probe mencurigakan; pemblokiran IP otomatis aktif pada ambang `15` pelanggaran dalam `5` menit (durasi blokir `15` menit), serta mendukung blokir/buka blokir manual oleh `SUPER_ADMIN`.
- **OTP Security**: OTP kedaluwarsa dalam `5` menit (auth) / `10` menit (refund), cooldown kirim ulang `60` detik (`429`), dan maksimal `5` kali salah input.
- **Kepemilikan Ketat**: User terautentikasi tidak dapat menyamar lewat payload email; guest tanpa login tidak dapat membatalkan pesanan milik akun terdaftar.

---

## Skema Database PostgreSQL

Sebanyak 15 tabel dikelola otomatis oleh `database.initSchema()` dan `setup.sql`:
- `events`, `ticket_categories`, `seats` — Katalog konser, kategori tiket, dan status kursi (`AVAILABLE` / `BOOKED`).
- `orders` — Transaksi pemesanan, metadata Midtrans (`snap_token`, `midtrans_transaction_id`, `payment_status`, `payment_expired_at`), `seat_checkins`, & status order.
- `refund_requests` — Pengajuan refund, data rekening, OTP verifikasi, & status (`OTP_SENT`, `PENDING`, `APPROVED`, `COMPLETED`, `REJECTED`, `WITHDRAWN`).
- `users`, `auth_otps` — Akun pelanggan, rekening refund default, preferensi `email_promo_opt_out`, dan OTP autentikasi.
- `promotions`, `user_promo_usages` — Kode promo, kuota penggunaan, dan pencatatan pemakaian per akun/order.
- `admin_users`, `audit_logs`, `blocked_ips` — Akun staf RBAC, jejak audit operasional/keamanan, dan daftar blokir IP.
- `email_broadcasts`, `email_broadcast_recipients`, `email_unsubscribes` — Riwayat broadcast pengumuman/promo, status pengiriman per penerima, dan daftar berhenti berlangganan.

---

## Pengujian & Pipeline CI/CD

### Menjalankan Pengujian Secara Lokal
```bash
cd be
go mod verify
go test -short -v -race ./...
go build ./...
```
> Menghilangkan flag `-short` akan menjalankan E2E integration test terhadap instance PostgreSQL lokal (memerlukan database aktif).

### GitHub Actions (`be/.github/workflows/ci.yml`)
Berjalan otomatis pada `push` (`main`, `master`, `refactor/**`) dan `pull_request` (`main`, `master`) pada matrix **`ubuntu-latest`** dan **`windows-latest`**:
1. `go mod verify` & `git diff --exit-code go.sum`
2. `go test -short -v -race ./...` (Linux) dan `go test -short -v ./...` (Windows)
3. `go build -v ./...` & kompilasi binary server (`bin/server` / `bin/server.exe`)
