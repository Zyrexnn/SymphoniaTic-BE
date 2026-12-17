-- Idempotent development seed for local QR check-in, sandbox payment, and refund testing.
-- Password for tester1@symphoniatic.id and tester2@symphoniatic.id: Tester123!

BEGIN;

INSERT INTO users (
    id, email, name, phone, password_hash, role, is_verified,
    default_refund_bank, default_refund_account, default_refund_holder,
    created_at, updated_at
)
VALUES
    (
        'usr-dev-tester-1',
        'tester1@symphoniatic.id',
        'Raden Bagus Prasetyo',
        '081234567801',
        '$2b$10$hgEiVBm9UBln2lcxLSiKq.Ib16sDIS3pYZKj9Jwce8Z4hVjEMCElC',
        'USER',
        TRUE,
        'BCA',
        '1234567890',
        'Raden Bagus Prasetyo',
        NOW(),
        NOW()
    ),
    (
        'usr-dev-tester-2',
        'tester2@symphoniatic.id',
        'Clarissa Wijaya',
        '081234567802',
        '$2b$10$hgEiVBm9UBln2lcxLSiKq.Ib16sDIS3pYZKj9Jwce8Z4hVjEMCElC',
        'USER',
        TRUE,
        'Mandiri',
        '0987654321',
        'Clarissa Wijaya',
        NOW(),
        NOW()
    )
ON CONFLICT (email) DO UPDATE SET
    name = EXCLUDED.name,
    phone = EXCLUDED.phone,
    password_hash = EXCLUDED.password_hash,
    is_verified = TRUE,
    updated_at = NOW();

INSERT INTO events (
    id, title, artist, venue, date, time, category, category_badge_color,
    image, audio_url, conductor, open_gate, address, organizer, subtitle,
    rundown, description, is_closed, event_date_time, status
)
VALUES
    (
        'evt-dev-today',
        'Gala Konser Malam Simfoni Nusantara',
        'Jakarta Philharmonic Ensemble',
        'Gedung Kesenian Jakarta, Pasar Baru',
        TO_CHAR((NOW() AT TIME ZONE 'Asia/Jakarta')::date, 'YYYY-MM-DD'),
        CASE
            WHEN EXTRACT(HOUR FROM (NOW() AT TIME ZONE 'Asia/Jakarta')) <= 21
                THEN TO_CHAR((NOW() AT TIME ZONE 'Asia/Jakarta') + INTERVAL '2 hours', 'HH24:MI') || ' WIB'
            ELSE '23:55 WIB'
        END,
        'SIMFONI UTAMA',
        'bg-blue-900/80 text-blue-200 border-blue-500/40',
        '/images/concerts/symphony-no-5.jpg',
        'https://www.soundhelix.com/examples/mp3/SoundHelix-Song-1.mp3',
        'Maestro Avip Priatna',
        CASE
            WHEN EXTRACT(HOUR FROM (NOW() AT TIME ZONE 'Asia/Jakarta')) >= 1
                THEN TO_CHAR((NOW() AT TIME ZONE 'Asia/Jakarta') - INTERVAL '1 hour', 'HH24:MI') || ' WIB'
            ELSE '00:01 WIB'
        END,
        'Jl. Gedung Kesenian No. 1, Pasar Baru, Jakarta Pusat',
        'SymphoniaTic Production',
        'Pertunjukan Malam Ini (Sample Pengujian Lokal)',
        '[{"time":"18:00 WIB","activity":"Open Gate & Registrasi QR"},{"time":"19:30 WIB","activity":"Pertunjukan Utama Orkes Simfoni"},{"time":"21:30 WIB","activity":"Selesai & Curtain Call"}]'::jsonb,
        'Konser simfoni malam ini untuk pengujian lokal alur QR check-in, sinkronisasi pembayaran, dan pelacakan kursi secara menyeluruh.',
        FALSE,
        NOW() + INTERVAL '2 hours',
        'SCHEDULED'
    ),
    (
        'evt-dev-future',
        'Symphony Gala: Malam Mozart & Mahler',
        'Orkestra Kamar Nusantara',
        'Aula Simfoni Jakarta, Kemayoran',
        TO_CHAR(((NOW() + INTERVAL '14 days') AT TIME ZONE 'Asia/Jakarta')::date, 'YYYY-MM-DD'),
        '19:30 WIB',
        'SIMFONI UTAMA',
        'bg-purple-900/80 text-purple-200 border-purple-500/40',
        '/images/concerts/piano-recital.jpg',
        'https://www.soundhelix.com/examples/mp3/SoundHelix-Song-2.mp3',
        'Maestro Addie MS',
        '18:00 WIB',
        'Jl. Benyamin Suaeb, Kemayoran, Jakarta Pusat',
        'SymphoniaTic Production',
        'Pertunjukan Klasik Romantis (H+14)',
        '[{"time":"18:00 WIB","activity":"Open Gate & Registrasi Tiket"},{"time":"19:30 WIB","activity":"Pertunjukan Utama"},{"time":"21:30 WIB","activity":"Curtain Call"}]'::jsonb,
        'Konser terjadwal 14 hari mendatang untuk pengujian alur pengajuan refund normal dengan OTP email dan bypass check-in konser masa depan.',
        FALSE,
        NOW() + INTERVAL '14 days',
        'SCHEDULED'
    )
ON CONFLICT (id) DO UPDATE SET
    date = EXCLUDED.date,
    time = EXCLUDED.time,
    open_gate = EXCLUDED.open_gate,
    event_date_time = EXCLUDED.event_date_time,
    status = 'SCHEDULED',
    is_closed = FALSE;

INSERT INTO ticket_categories (id, event_id, name, price, quota, remaining_quota)
VALUES
    ('cat-dev-vip', 'evt-dev-today', 'VIP Pit (Depan Panggung)', 1500000, 10, 8),
    ('cat-dev-reg', 'evt-dev-today', 'CAT 1 (Balkon Utama)', 750000, 10, 8),
    ('cat-dev-fut-vip', 'evt-dev-future', 'VIP Diamond', 1250000, 10, 9)
ON CONFLICT (id) DO NOTHING;

INSERT INTO seats (id, event_id, category_id, seat_code, row_label, seat_number, status)
SELECT
    'seat-dev-vip-' || n,
    'evt-dev-today',
    'cat-dev-vip',
    'A-' || n,
    'A',
    n,
    'AVAILABLE'
FROM generate_series(1, 10) AS n
ON CONFLICT (event_id, seat_code) DO NOTHING;

INSERT INTO seats (id, event_id, category_id, seat_code, row_label, seat_number, status)
SELECT
    'seat-dev-reg-' || n,
    'evt-dev-today',
    'cat-dev-reg',
    'B-' || n,
    'B',
    n,
    'AVAILABLE'
FROM generate_series(1, 10) AS n
ON CONFLICT (event_id, seat_code) DO NOTHING;

INSERT INTO seats (id, event_id, category_id, seat_code, row_label, seat_number, status)
SELECT
    'seat-dev-fut-' || n,
    'evt-dev-future',
    'cat-dev-fut-vip',
    'A-' || n,
    'A',
    n,
    'AVAILABLE'
FROM generate_series(1, 10) AS n
ON CONFLICT (event_id, seat_code) DO NOTHING;

INSERT INTO orders (
    id, order_code, user_id, event_id, category_id, event_title, artist, venue, date,
    category_name, quantity, total_price, promo_code, discount_amount,
    user_name, user_email, qr_code, seat_numbers, attendee_names, checked_in_seats,
    status, payment_method, snap_token, payment_status, payment_expired_at, created_at
)
VALUES
    (
        'ord-dev-pend',
        'SYM-DEVPND',
        'usr-dev-tester-1',
        'evt-dev-today',
        'cat-dev-vip',
        'Gala Konser Malam Simfoni Nusantara',
        'Jakarta Philharmonic Ensemble',
        'Gedung Kesenian Jakarta, Pasar Baru',
        TO_CHAR((NOW() AT TIME ZONE 'Asia/Jakarta')::date, 'YYYY-MM-DD'),
        'VIP Pit (Depan Panggung)',
        1,
        1500000,
        '',
        0,
        'Raden Bagus Prasetyo',
        'tester1@symphoniatic.id',
        'QR-SYM-DEVPND',
        'A-1',
        '["Raden Bagus Prasetyo"]',
        '',
        'PENDING_PAYMENT',
        'MIDTRANS_SNAP',
        'dev-snap-token-pend',
        'pending',
        NOW() + INTERVAL '24 hours',
        NOW()
    ),
    (
        'ord-dev-qr1',
        'SYM-DEVQR1',
        'usr-dev-tester-1',
        'evt-dev-today',
        'cat-dev-vip',
        'Gala Konser Malam Simfoni Nusantara',
        'Jakarta Philharmonic Ensemble',
        'Gedung Kesenian Jakarta, Pasar Baru',
        TO_CHAR((NOW() AT TIME ZONE 'Asia/Jakarta')::date, 'YYYY-MM-DD'),
        'VIP Pit (Depan Panggung)',
        1,
        1500000,
        '',
        0,
        'Raden Bagus Prasetyo',
        'tester1@symphoniatic.id',
        'QR-SYM-DEVQR1',
        'A-2',
        '["Raden Bagus Prasetyo"]',
        '',
        'ISSUED',
        'QRIS',
        '',
        'settlement',
        NULL,
        NOW()
    ),
    (
        'ord-dev-qr2',
        'SYM-DEVQR2',
        'usr-dev-tester-1',
        'evt-dev-today',
        'cat-dev-reg',
        'Gala Konser Malam Simfoni Nusantara',
        'Jakarta Philharmonic Ensemble',
        'Gedung Kesenian Jakarta, Pasar Baru',
        TO_CHAR((NOW() AT TIME ZONE 'Asia/Jakarta')::date, 'YYYY-MM-DD'),
        'CAT 1 (Balkon Utama)',
        2,
        1500000,
        '',
        0,
        'Raden Bagus Prasetyo',
        'tester1@symphoniatic.id',
        'QR-SYM-DEVQR2',
        'B-1, B-2',
        '["Raden Bagus Prasetyo","Clarissa Wijaya"]',
        '',
        'ISSUED',
        'BCA_VA',
        '',
        'settlement',
        NULL,
        NOW()
    ),
    (
        'ord-dev-ref1',
        'SYM-DEVREF',
        'usr-dev-tester-2',
        'evt-dev-future',
        'cat-dev-fut-vip',
        'Symphony Gala: Malam Mozart & Mahler',
        'Orkestra Kamar Nusantara',
        'Aula Simfoni Jakarta, Kemayoran',
        TO_CHAR(((NOW() + INTERVAL '14 days') AT TIME ZONE 'Asia/Jakarta')::date, 'YYYY-MM-DD'),
        'VIP Diamond',
        1,
        1250000,
        '',
        0,
        'Clarissa Wijaya',
        'tester2@symphoniatic.id',
        'QR-SYM-DEVREF',
        'A-1',
        '["Clarissa Wijaya"]',
        '',
        'ISSUED',
        'QRIS',
        '',
        'settlement',
        NULL,
        NOW()
    )
ON CONFLICT (order_code) DO UPDATE SET
    payment_expired_at = EXCLUDED.payment_expired_at
WHERE orders.status = 'PENDING_PAYMENT';

UPDATE orders
SET paid_at = COALESCE(paid_at, NOW())
WHERE order_code IN ('SYM-DEVQR1', 'SYM-DEVQR2', 'SYM-DEVREF');

UPDATE seats s
SET status = 'BOOKED', order_id = o.id
FROM orders o
WHERE o.id = 'ord-dev-pend'
  AND o.status IN ('PENDING_PAYMENT', 'ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
  AND s.event_id = 'evt-dev-today'
  AND s.seat_code = 'A-1'
  AND s.status = 'AVAILABLE';

UPDATE seats s
SET status = 'BOOKED', order_id = o.id
FROM orders o
WHERE o.id = 'ord-dev-qr1'
  AND o.status IN ('PENDING_PAYMENT', 'ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
  AND s.event_id = 'evt-dev-today'
  AND s.seat_code = 'A-2'
  AND s.status = 'AVAILABLE';

UPDATE seats s
SET status = 'BOOKED', order_id = o.id
FROM orders o
WHERE o.id = 'ord-dev-qr2'
  AND o.status IN ('PENDING_PAYMENT', 'ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
  AND s.event_id = 'evt-dev-today'
  AND s.seat_code IN ('B-1', 'B-2')
  AND s.status = 'AVAILABLE';

UPDATE seats s
SET status = 'BOOKED', order_id = o.id
FROM orders o
WHERE o.id = 'ord-dev-ref1'
  AND o.status IN ('PENDING_PAYMENT', 'ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
  AND s.event_id = 'evt-dev-future'
  AND s.seat_code = 'A-1'
  AND s.status = 'AVAILABLE';

COMMIT;
