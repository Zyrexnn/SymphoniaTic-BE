# SymphoniaTic Backend REST API

![Go Version](https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat-square&logo=go&logoColor=white)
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
| **Static Uploads** | `http://localhost:8082/uploads` | Aset poster konser yang diunggah admin |

---

## Arsitektur & Pola Desain

Backend mengadopsi pemisahan lapisan **Controller → Repository → Database** berbasis interface dan native SQL:

```text
be/
├── cmd/server/
│   ├── main.go                 # Entrypoint, wiring DI, CORS, rate limiter, router, sweeper & graceful shutdown
│   └── main_test.go            # Pengujian segregasi otorisasi RBAC & rate limiter
├── config/
│   ├── config.go               # Loader konfigurasi terpusat (.env + default aman)
│   └── config_test.go          # Pengujian parsing konfigurasi
├── controllers/                # HTTP handlers per domain (validasi input, auth context, APIResponse)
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
│   └── security_controller.go  # Pencarian audit log & manajemen IP blocklist
├── database/                   # Connection pool PostgreSQL & auto-migration initSchema()
├── middleware/                 # RequireUserAuth, RequireAdminAuth(roles...), IPBlocklistManager
├── models/                     # Struct request, entity database, & APIResponse envelope
├── repositories/               # Interface & implementasi native SQL + repository_mock.go
├── services/                   # Midtrans client, bounded email worker pool, templates HTML (embed.FS), scheduler
└── utils/                      # JWT user/admin, bcrypt hashing, parser tanggal/jam Indonesia
```

### Karakteristik Teknis Utama
- **Concurrency-Safe Ticket War (`SELECT ... FOR UPDATE`)**: Pemesanan, pembatalan, *expiry sweeper*, dan *check-in* mengunci baris terkait di PostgreSQL sehingga mencegah *overselling* kuota maupun kursi ganda.
- **Integrasi Midtrans Snap & Core API**: Pembuatan token Snap, verifikasi *signature SHA-512* pada webhook notifikasi, sinkronisasi manual status transaksi, serta `CancelTransaction` dan `ExpireTransaction` ke Midtrans Core API.
- **Background Schedulers**:
  - `StartEventCompletionScheduler`: Menandai konser yang telah selesai menjadi `COMPLETED` secara berkala.
  - `startPendingOrderExpirySweeper`: Melepaskan kursi, kuota tiket, dan kuota promo untuk pesanan `PENDING_PAYMENT` yang melewati `payment_expired_at` sekaligus memanggil Midtrans Expire API.
- **Bounded Email Worker Pool**: Antrean email berpenyangga (kapasitas 200 job, 5 worker) dengan fallback non-blocking dan template HTML ter-embed (`embed.FS`).
- **Graceful Shutdown**: Menangani `SIGINT`/`SIGTERM` untuk menghentikan scheduler, menutup server Fiber, menguras antrean email, dan menutup pool database.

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
Schema database dan seed data awal otomatis diinisialisasi saat boot melalui `database.initSchema()`. Untuk eksekusi manual skema SQL, gunakan `psql -h localhost -U symphoniatic -d symphoniatic_db -f setup.sql`.

### Build Script Lintas Platform
- **Linux / macOS (`Makefile`)**: `make test`, `make test-race`, `make build`, `make run`, `make tidy`, `make clean`
- **Windows (`build.ps1`)**: `.\build.ps1 test`, `.\build.ps1 test-race`, `.\build.ps1 build`, `.\build.ps1 run`

---

## Variabel Lingkungan (`.env`)

| Variabel | Default | Keterangan |
| :--- | :--- | :--- |
| `PORT` | `8082` | Port HTTP server REST API |
| `FRONTEND_BASE_URL` | `http://localhost:4321` | Base URL frontend untuk tautan absolut pada email (`/refund`, `/unsubscribe`) |
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `DB_SSLMODE` | `localhost`, `5432`, ..., `disable` | Kredensial koneksi PostgreSQL |
| `JWT_SECRET` | *(Wajib diisi)* | Secret key penandatanganan token JWT user & staf |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_SENDER_EMAIL`, `SMTP_SENDER_NAME` | `localhost`, `1025`, ... | Konfigurasi relay SMTP (Mailpit pada lokal/staging) |
| `SUPER_ADMIN_USERNAME` / `SUPER_ADMIN_PASSWORD` | `superadmin` / `123` | Akun seed awal Super Admin (hanya untuk seed awal lokal) |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | `admin` / `123` | Akun seed awal Admin Operasional |
| `PETUGAS_USERNAME` / `PETUGAS_PASSWORD` | `petugas` / `123` | Akun seed awal Petugas Gate |
| `ALLOW_FUTURE_CHECKIN` | `false` | Set `true` khusus uji coba scan tiket konser masa depan |
| `MIDTRANS_IS_PRODUCTION` | `false` | `false` untuk Sandbox, `true` untuk Production (menonaktifkan `/sandbox-simulate`) |
| `MIDTRANS_SERVER_KEY`, `MIDTRANS_CLIENT_KEY`, `MIDTRANS_SIGNATURE_SECRET_KEY` | - | Kredensial Midtrans Snap & verifikasi webhook |
| `MIDTRANS_EXPIRY_MINUTES` | `15` | Batas waktu pembayaran transaksi `PENDING_PAYMENT` |
| `ALLOW_SANDBOX_SIMULATION` | `false` | Opsional (`false` default). Mode riil memakai simulator Midtrans; set `true` (bersama `PUBLIC_ALLOW_SANDBOX_SIMULATION=true` di FE) untuk mengaktifkan tombol pintas simulasi lokal saat non-produksi |

---

## Alur Siklus Hidup Pesanan & Pembayaran

1. **Checkout (`POST /api/v1/orders`, Snap-First)**:
   - Mengunci kategori tiket, kursi, dan promo di PostgreSQL. Pembeli tidak memilih metode bayar di form; backend menetapkan `payment_method = MIDTRANS_SNAP` (atau `FREE` bila total Rp0 setelah promo).
   - Untuk total > 0, menghasilkan order berstatus `PENDING_PAYMENT` dan meminta token Snap ke Midtrans tanpa membatasi `enabled_payments`. Jika Snap gagal, kompensasi `FailPendingOrder` langsung melepaskan seluruh inventori.
2. **Penyelesaian atau Pembatalan Pembayaran**:
   - **Lunas (Webhook / Polling Sync / Simulasi Opsional)**: Frontend melakukan polling otomatis (`POST /api/v1/orders/:orderCode/sync-payment`) tiap 5 detik (dengan backoff hingga 30 detik) karena webhook Midtrans tidak dapat menembus `localhost`. Saat lunas, `ProcessMidtransPaymentUpdate` memperbarui `payment_method` sesuai kanal asli dari Midtrans, membersihkan `payment_account` bila bukan e-wallet, mengubah status menjadi `ISSUED`, dan mengirim email E-Ticket.
   - **Dua Mode Pengujian Lokal**:
     - **Mode Riil (Default)**: `ALLOW_SANDBOX_SIMULATION=false` dan `PUBLIC_ALLOW_SANDBOX_SIMULATION=false`. Panel simulasi 1-klik tersembunyi (endpoint `/sandbox-simulate` mengembalikan 403), dan pembayaran diuji langsung memakai metode serta simulator/akun sandbox Midtrans.
     - **Mode Pintas (Opsional)**: Set kedua flag menjadi `true` saat `MIDTRANS_IS_PRODUCTION=false` dan restart BE + FE untuk memunculkan tombol "Simulasi Lunas (1-Klik)" dan "Simulasi Expired". Keduanya selalu nonaktif saat `MIDTRANS_IS_PRODUCTION=true`.
   - **Dibatalkan User/Guest (`POST /api/v1/orders/:orderCode/cancel` atau `/user/orders/:orderCode/cancel`)**: Memverifikasi kepemilikan (JWT `user_id` untuk akun terdaftar; email pemesan untuk pesanan guest), memanggil Midtrans Cancel API, mengubah status menjadi `CANCELLED`, dan mengembalikan kuota tiket, kursi, serta promo.
   - **Kedaluwarsa (`ExpireStalePendingOrderCodes`)**: Sweeper periodik mengubah status menjadi `EXPIRED`, memanggil Midtrans Expire API, dan melepaskan inventori.
3. **Gate Check-In & Undo Check-In**:
   - `POST /api/v1/admin/tickets/checkin` memvalidasi konser aktif, jadwal Open Gate, dan mendukung *per-seat check-in* untuk tiket jamak.
   - `POST /api/v1/admin/tickets/undo-checkin` mengembalikan status `CHECKED_IN` menjadi `ISSUED` bila terjadi kesalahan pindai petugas.
4. **Refund & Penarikan Pengajuan**:
   - Pengajuan refund (via OTP publik `/refunds/submit` atau 1-klik member `/user/orders/:orderCode/refund`) mengubah order menjadi `REFUND_REQUESTED`.
   - User dapat menarik kembali pengajuan selama masih `PENDING` (`WithdrawRefund`) sehingga tiket kembali `ISSUED`.
   - Saat admin menyetujui (`APPROVED` / `COMPLETED`) atau menjalankan *Batch Refund* konser batal, kuota kategori, kursi, **dan kuota/riwayat pemakaian promo** ikut dikembalikan.

---

## Referensi Endpoint API (`/api/v1`)

Seluruh respons dibungkus format standar `{ "success": boolean, "message": string, "data": any, "error"?: string }`.

### Publik & Transaksi
| Method | Endpoint | Keterangan |
| :--- | :--- | :--- |
| `GET` | `/events`, `/events/:id`, `/events/:id/seats` | Katalog konser, detail, & denah ketersediaan kursi |
| `POST` | `/orders` | Buat pesanan baru & inisiasi Midtrans Snap |
| `POST` | `/orders/:orderCode/cancel` | Batalkan pesanan `PENDING_PAYMENT` (JWT user atau email guest) |
| `POST` | `/orders/:orderCode/sync-payment` | Sinkronisasi status pembayaran langsung ke Midtrans |
| `POST` | `/orders/:orderCode/sandbox-simulate` | Simulasi `settlement` / `expire` / `cancel` (Non-Production Only) |
| `POST` | `/payments/midtrans/notification` | Webhook notifikasi Midtrans (verifikasi signature SHA-512) |
| `GET` | `/tickets/lookup?code=...` | Lookup status & detail tiket berdasarkan kode order |
| `GET` / `POST` | `/promos/active`, `/promos/validate` | Daftar promo aktif & kalkulasi validasi diskon |
| `POST` | `/refunds/request-otp`, `/refunds/submit`, `/refunds/status` | Alur refund publik terverifikasi OTP |
| `POST` | `/refunds/:orderCode/withdraw` | Batalkan pengajuan refund `PENDING` oleh pemohon |
| `GET` / `POST` | `/unsubscribe?token=...` | Berhenti berlangganan email promo |

### Autentikasi & Akun User (`/auth` & `/user`)
| Method | Endpoint | Auth | Keterangan |
| :--- | :--- | :--- | :--- |
| `POST` | `/auth/register/request-otp`, `/auth/register/verify-otp` | Public | Registrasi akun via OTP email |
| `POST` | `/auth/login/password`, `/auth/login/request-otp`, `/auth/login/verify-otp` | Public | Login password atau OTP email |
| `POST` | `/auth/forgot-password/request-otp`, `/verify-otp`, `/reset` | Public | Pemulihan kata sandi 3 langkah |
| `GET` | `/auth/me` | Bearer User | Ambil profil akun aktif |
| `GET` | `/user/orders`, `/user/orders/:orderCode`, `/user/dashboard-summary` | Bearer User | Daftar pesanan, detail, & metrik ringkasan akun |
| `POST` | `/user/orders/:orderCode/cancel` | Bearer User | Batalkan pesanan `PENDING_PAYMENT` milik akun |
| `POST` | `/user/orders/:orderCode/resend-eticket` | Bearer User | Kirim ulang email E-Ticket (status aktif/lunas) |
| `PATCH` | `/user/orders/:orderCode/attendees` | Bearer User | Ubah nama pemegang tiket sebelum check-in |
| `POST` | `/user/orders/:orderCode/refund`, `/user/orders/:orderCode/refund/withdraw` | Bearer User | Ajukan refund langsung atau batalkan pengajuan `PENDING` |
| `GET` | `/user/refunds` | Bearer User | Riwayat pengajuan refund akun |
| `PUT` / `POST` | `/user/profile`, `/user/change-password` | Bearer User | Perbarui profil, rekening refund default, opt-out promo, & password |

### Portal Operasional (`/admin`)
| Role | Endpoint Utama |
| :--- | :--- |
| **Public** | `POST /admin/login` |
| **`ADMIN` & `PETUGAS`** | `GET /admin/orders`, `POST /admin/tickets/checkin`, `POST /admin/tickets/undo-checkin`, `GET /admin/tickets/attendance-summary` |
| **`ADMIN`** | `GET /admin/dashboard`, `POST /admin/upload`, Event CRUD + `/toggle-close` + `/cancel` + `/reschedule` + `/batch-refund`, Category CRUD, `PATCH /admin/orders/:id/status`, Refunds (`GET`, `PATCH /:id/status`), Promos CRUD, Broadcasts CRUD + `/retry` |
| **`SUPER_ADMIN`** | Staff CRUD + `/status` + `/reset-password`, `GET /admin/audit-logs`, `GET /admin/audit-logs/search`, Security Blocked IPs (`GET`, `POST`, `DELETE`) |

---

## Keamanan, Rate Limiting & RBAC

- **Rate Limiting**: Pembatasan request per IP untuk registrasi/login/lupa password (`10/menit`), pembuatan order (`15/menit`), lookup/sync (`30/menit`), dan webhook (`60/menit`).
- **IP Blocklist & Security Audit Middleware**: Mencatat percobaan `401`/`403` dan probe mencurigakan, serta mendukung pemblokiran IP otomatis maupun manual oleh `SUPER_ADMIN`.
- **OTP Security**: OTP kedaluwarsa dalam 5 menit (auth) / 10 menit (refund), cooldown kirim ulang 60 detik (`429`), dan maksimal 5 kali salah input.
- **Kepemilikan Ketat**: User terautentikasi tidak dapat menyamar lewat payload email; guest tanpa login tidak dapat membatalkan pesanan milik akun terdaftar.

---

## Skema Database PostgreSQL

Tabel utama yang dikelola oleh `database.initSchema()` dan `setup.sql`:
- `events`, `ticket_categories`, `seats` — Katalog konser, kategori tiket, dan status kursi (`AVAILABLE` / `BOOKED`).
- `orders` — Transaksi pemesanan, metadata Midtrans (`snap_token`, `midtrans_transaction_id`, `payment_status`, `payment_expired_at`), `seat_checkins`, & status order.
- `refund_requests` — Pengajuan refund, data rekening, OTP verifikasi, & status (`OTP_SENT`, `PENDING`, `APPROVED`, `COMPLETED`, `REJECTED`, `WITHDRAWN`).
- `users`, `auth_otps` — Akun pelanggan, rekening refund default, preferensi `email_promo_opt_out`, dan OTP autentikasi.
- `promotions`, `user_promo_usages` — Kode promo, kuota penggunaan, dan pencatatan pemakaian per akun/order.
- `admin_users`, `audit_logs`, `blocked_ips` — Akun staf RBAC, jejak audit operasional/keamanan, dan daftar blokir IP.
- `email_broadcasts`, `email_broadcast_logs` — Riwayat broadcast pengumuman/promo dan status pengiriman per penerima.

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

### GitHub Actions (`.github/workflows/ci.yml`)
Berjalan otomatis pada `push` (`main`, `master`, `refactor/**`) dan `pull_request` (`main`, `master`) di matrix **`ubuntu-latest`**, **`macos-latest`**, dan **`windows-latest`**:
1. `go mod verify` & `git diff --exit-code go.sum`
2. `go test -short -v -race ./...` (Linux/macOS) dan `go test -short -v ./...` (Windows)
3. `go build -v ./...` & kompilasi binary server
