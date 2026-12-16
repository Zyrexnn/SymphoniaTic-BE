package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/services"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

type orderRepository struct {
	db *sql.DB
}

func NewOrderRepository(db *sql.DB) OrderRepository {
	return &orderRepository{db: db}
}

func lockUserPurchaseLimit(ctx context.Context, tx *sql.Tx, eventID, email string) error {
	key := eventID + "|" + strings.ToLower(strings.TrimSpace(email))
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", key); err != nil {
		return fmt.Errorf("gagal mengunci batas pembelian pengguna: %w", err)
	}
	return nil
}

func defaultPaymentExpiry(now time.Time) time.Time {
	minutes := 15
	if raw := strings.TrimSpace(os.Getenv("MIDTRANS_EXPIRY_MINUTES")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			minutes = parsed
		}
	}
	return now.Add(time.Duration(minutes) * time.Minute)
}

func (r *orderRepository) CreateOrder(ctx context.Context, req *models.CreateOrderRequest, authenticatedUserID string) (*models.OrderRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi basis data: %w", err)
	}
	defer tx.Rollback()

	// Memeriksa status penutupan konser terlebih dahulu sebelum mengunci baris kategori tiket guna meminimalkan durasi dan contention row lock
	if req.EventID == "" && req.TicketCategoryID != "" {
		_ = tx.QueryRowContext(ctx, "SELECT event_id FROM ticket_categories WHERE id = $1", req.TicketCategoryID).Scan(&req.EventID)
	}

	var evtTitle, evtArtist, evtVenue, evtDate, evtTime, evtOpenGate, evtAddress, evtStatus string
	var evtClosed bool
	var rawEventDateTime sql.NullTime
	var rawSalesEndAt sql.NullTime
	err = tx.QueryRowContext(ctx, `
		SELECT title, artist, venue, date, time, COALESCE(open_gate, ''), COALESCE(address, ''), is_closed, COALESCE(status, 'SCHEDULED'), event_date_time, sales_end_at
		FROM events
		WHERE id = $1
	`, req.EventID).Scan(&evtTitle, &evtArtist, &evtVenue, &evtDate, &evtTime, &evtOpenGate, &evtAddress, &evtClosed, &evtStatus, &rawEventDateTime, &rawSalesEndAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data konser: %w", err)
	}

	if strings.EqualFold(evtStatus, "CANCELLED") {
		return nil, ErrEventCancelled
	}

	evalEvent := models.EventItem{
		IsClosed: evtClosed,
		Status:   evtStatus,
	}
	if rawEventDateTime.Valid && !rawEventDateTime.Time.IsZero() {
		t := rawEventDateTime.Time
		evalEvent.EventDateTime = &t
	} else if dt, parseErr := utils.ParseConcertDateTime(evtDate, evtTime); parseErr == nil && !dt.IsZero() {
		evalEvent.EventDateTime = &dt
	}
	if rawSalesEndAt.Valid && !rawSalesEndAt.Time.IsZero() {
		t := rawSalesEndAt.Time
		evalEvent.SalesEndAt = &t
	}
	if !evalEvent.IsSalesOpen(time.Now()) {
		return nil, ErrEventClosed
	}

	if req.UserName == "" && authenticatedUserID != "" {
		_ = tx.QueryRowContext(ctx, "SELECT name FROM users WHERE id = $1", authenticatedUserID).Scan(&req.UserName)
	}

	if err := lockUserPurchaseLimit(ctx, tx, req.EventID, req.UserEmail); err != nil {
		return nil, err
	}

	// Validasi batas akumulatif per akun/email per konser sebelum mengunci baris kategori tiket.
	maxTicketsPerUser := 2
	if authenticatedUserID != "" {
		maxTicketsPerUser = 4
	}
	var existingPurchasedQty int
	err = tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(quantity), 0)
		FROM orders
		WHERE event_id = $1
		  AND UPPER(status) NOT IN ('REFUNDED', 'CANCELLED', 'EXPIRED', 'FAILED')
		  AND (($2 <> '' AND user_id = $2) OR LOWER(user_email) = LOWER($3))
	`, req.EventID, authenticatedUserID, req.UserEmail).Scan(&existingPurchasedQty)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("gagal memeriksa batas pembelian tiket pengguna: %w", err)
	}
	if existingPurchasedQty+req.Quantity > maxTicketsPerUser {
		remainingAllowance := maxTicketsPerUser - existingPurchasedQty
		if remainingAllowance < 0 {
			remainingAllowance = 0
		}
		return nil, fmt.Errorf("%w (maksimal %d tiket per akun untuk konser ini, sisa kuota Anda: %d)", ErrUserTicketLimitExceeded, maxTicketsPerUser, remainingAllowance)
	}

	// Row locking FOR UPDATE untuk menjamin konsistensi kuota saat persaingan transaksi tinggi (ticket war)
	var catID, eventID, catName string
	var price float64
	var quota, remainingQuota int
	err = tx.QueryRowContext(ctx, `
		SELECT id, event_id, name, price, quota, remaining_quota
		FROM ticket_categories
		WHERE id = $1 AND event_id = $2
		FOR UPDATE
	`, req.TicketCategoryID, req.EventID).Scan(&catID, &eventID, &catName, &price, &quota, &remainingQuota)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal memverifikasi kuota tiket: %w", err)
	}

	if remainingQuota < req.Quantity {
		return nil, fmt.Errorf("%w (sisa kuota: %d)", ErrQuotaExceeded, remainingQuota)
	}

	normalizedSeats := make([]string, 0, len(req.SeatNumbers))
	seenSeats := make(map[string]bool, len(req.SeatNumbers))
	for _, rawCode := range req.SeatNumbers {
		code := strings.ToUpper(strings.TrimSpace(rawCode))
		if code != "" && !seenSeats[code] {
			seenSeats[code] = true
			normalizedSeats = append(normalizedSeats, code)
		}
	}

	if len(req.SeatNumbers) > 0 && len(normalizedSeats) != req.Quantity {
		return nil, fmt.Errorf("%w (jumlah kursi dipilih %d, dibutuhkan %d)", ErrInvalidSeatSelection, len(normalizedSeats), req.Quantity)
	}

	var assignedSeatIDs []string
	var assignedSeatCodes []string

	if len(normalizedSeats) > 0 {
		seatRows, err := tx.QueryContext(ctx, `
			SELECT id, seat_code, category_id, status
			FROM seats
			WHERE event_id = $1 AND seat_code = ANY($2)
			FOR UPDATE
		`, eventID, pq.Array(normalizedSeats))
		if err != nil {
			return nil, fmt.Errorf("gagal memverifikasi ketersediaan kursi: %w", err)
		}

		type lockedSeat struct {
			id         string
			seatCode   string
			categoryID string
			status     string
		}
		foundByCode := make(map[string]lockedSeat, len(normalizedSeats))
		for seatRows.Next() {
			var ls lockedSeat
			if err := seatRows.Scan(&ls.id, &ls.seatCode, &ls.categoryID, &ls.status); err != nil {
				seatRows.Close()
				return nil, fmt.Errorf("gagal membaca status kursi: %w", err)
			}
			foundByCode[strings.ToUpper(ls.seatCode)] = ls
		}
		if err := seatRows.Err(); err != nil {
			seatRows.Close()
			return nil, fmt.Errorf("kesalahan membaca data kursi: %w", err)
		}
		seatRows.Close()

		if len(foundByCode) != len(normalizedSeats) {
			return nil, fmt.Errorf("%w (nomor kursi tidak terdaftar pada konser ini)", ErrInvalidSeatSelection)
		}

		for _, code := range normalizedSeats {
			ls := foundByCode[code]
			if ls.categoryID != catID {
				return nil, fmt.Errorf("%w (kursi %s tidak termasuk dalam kategori %s)", ErrInvalidSeatSelection, ls.seatCode, catName)
			}
			if strings.ToUpper(ls.status) != "AVAILABLE" {
				return nil, fmt.Errorf("%w: kursi %s", ErrSeatUnavailable, ls.seatCode)
			}
			assignedSeatIDs = append(assignedSeatIDs, ls.id)
			assignedSeatCodes = append(assignedSeatCodes, ls.seatCode)
		}
	} else {
		seatRows, err := tx.QueryContext(ctx, `
			SELECT id, seat_code
			FROM seats
			WHERE event_id = $1 AND category_id = $2 AND status = 'AVAILABLE'
			ORDER BY row_label ASC, seat_number ASC
			LIMIT $3
			FOR UPDATE
		`, eventID, catID, req.Quantity)
		if err != nil {
			return nil, fmt.Errorf("gagal mengalokasikan kursi otomatis: %w", err)
		}
		for seatRows.Next() {
			var sid, scode string
			if err := seatRows.Scan(&sid, &scode); err != nil {
				seatRows.Close()
				return nil, fmt.Errorf("gagal membaca kursi otomatis: %w", err)
			}
			assignedSeatIDs = append(assignedSeatIDs, sid)
			assignedSeatCodes = append(assignedSeatCodes, scode)
		}
		if err := seatRows.Err(); err != nil {
			seatRows.Close()
			return nil, fmt.Errorf("kesalahan iterasi alokasi kursi otomatis: %w", err)
		}
		seatRows.Close()

		if len(assignedSeatIDs) > 0 && len(assignedSeatIDs) < req.Quantity {
			return nil, fmt.Errorf("%w (kursi fisik tersedia hanya %d)", ErrSeatUnavailable, len(assignedSeatIDs))
		}
	}

	newRemaining := remainingQuota - req.Quantity
	_, err = tx.ExecContext(ctx, `
		UPDATE ticket_categories
		SET remaining_quota = $1
		WHERE id = $2
	`, newRemaining, catID)
	if err != nil {
		return nil, fmt.Errorf("gagal memperbarui sisa kuota tiket: %w", err)
	}

	randomCode, err := utils.GenerateCryptoAlphanumericCode(8)
	if err != nil {
		randomCode = fmt.Sprintf("%08X", time.Now().UnixNano()&0xFFFFFFFF)
	}
	orderCode := "SYM-" + randomCode
	orderID := uuid.New().String()
	qrCode := fmt.Sprintf("QR-%s", orderCode)
	seatNumbersStr := strings.Join(assignedSeatCodes, ", ")
	resolvedAttendees := models.ResolveAttendeeNames(req.AttendeeNames, req.UserName, req.Quantity)
	attendeeNamesJSON := models.EncodeAttendeeNames(resolvedAttendees)
	subtotal := price * float64(req.Quantity)
	dateFull := fmt.Sprintf("%s @ %s", evtDate, evtTime)
	now := time.Now()

	var appliedPromoID, appliedPromoCode string
	var discountAmount float64
	cleanPromoCode := strings.ToUpper(strings.TrimSpace(req.PromoCode))
	if cleanPromoCode != "" {
		var promo models.Promotion
		err = tx.QueryRowContext(ctx, `
			SELECT id, code, discount_type, discount_value, COALESCE(min_order_amount, 0),
			       COALESCE(max_discount_amount, 0), is_member_only, COALESCE(is_active, TRUE), remaining_quota, valid_from, valid_until
			FROM promotions
			WHERE UPPER(code) = $1
			FOR UPDATE
		`, cleanPromoCode).Scan(
			&promo.ID, &promo.Code, &promo.DiscountType, &promo.DiscountVal, &promo.MinOrderAmount,
			&promo.MaxDiscount, &promo.IsMemberOnly, &promo.IsActive, &promo.RemainingQuota, &promo.ValidFrom, &promo.ValidUntil,
		)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrPromoInvalid
			}
			return nil, fmt.Errorf("gagal memverifikasi kode promo: %w", err)
		}
		if !promo.IsActive {
			return nil, ErrPromoInactive
		}
		if promo.IsMemberOnly && authenticatedUserID == "" {
			return nil, ErrPromoMemberOnly
		}
		if now.Before(promo.ValidFrom) || now.After(promo.ValidUntil) {
			return nil, ErrPromoExpired
		}
		if promo.RemainingQuota <= 0 {
			return nil, ErrPromoQuotaExceeded
		}
		if subtotal < promo.MinOrderAmount {
			return nil, fmt.Errorf("%w (minimal Rp %.0f)", ErrPromoMinOrderNotMet, promo.MinOrderAmount)
		}

		if authenticatedUserID != "" {
			var alreadyUsed bool
			if err := tx.QueryRowContext(ctx, `
				SELECT EXISTS(SELECT 1 FROM user_promo_usages WHERE promotion_id = $1 AND user_id = $2)
			`, promo.ID, authenticatedUserID).Scan(&alreadyUsed); err != nil {
				return nil, fmt.Errorf("gagal memeriksa riwayat pemakaian promo: %w", err)
			}
			if alreadyUsed {
				return nil, ErrPromoAlreadyUsed
			}
		} else if strings.TrimSpace(req.UserEmail) != "" {
			var alreadyUsed bool
			err := tx.QueryRowContext(ctx, `
				SELECT EXISTS(
					SELECT 1 FROM orders
					WHERE LOWER(user_email) = LOWER($1)
					  AND UPPER(promo_code) = $2
					  AND UPPER(status) NOT IN ('REFUNDED', 'CANCELLED', 'EXPIRED', 'FAILED')
				)
			`, req.UserEmail, promo.Code).Scan(&alreadyUsed)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("gagal memeriksa riwayat pemakaian promo tamu: %w", err)
			}
			if alreadyUsed {
				return nil, ErrPromoAlreadyUsed
			}
		}

		discountAmount = promo.CalculateDiscount(subtotal)
		appliedPromoID = promo.ID
		appliedPromoCode = promo.Code

		if _, err := tx.ExecContext(ctx, `
			UPDATE promotions SET remaining_quota = remaining_quota - 1 WHERE id = $1
		`, promo.ID); err != nil {
			return nil, fmt.Errorf("gagal memperbarui kuota promo: %w", err)
		}
	}

	totalPrice := math.Max(0, subtotal-discountAmount)

	paymentMethod := strings.ToUpper(strings.TrimSpace(req.PaymentMethod))
	if paymentMethod == "" {
		paymentMethod = "SANDBOX_PAYMENT"
	}
	paymentAccount := strings.TrimSpace(req.PaymentAccount)
	paymentAccountHolder := strings.TrimSpace(req.PaymentAccountHolder)
	if paymentAccountHolder == "" {
		paymentAccountHolder = req.UserName
	}

	initialStatus := "PENDING_PAYMENT"
	initialPaymentStatus := "pending"
	var initialPaidAt *time.Time
	if totalPrice <= 0 {
		initialStatus = "ISSUED"
		initialPaymentStatus = "settlement"
		paidNow := now
		initialPaidAt = &paidNow
	}

	defaultExpiry := defaultPaymentExpiry(now)
	var paymentExpiredAt interface{}
	if initialStatus == "PENDING_PAYMENT" {
		paymentExpiredAt = defaultExpiry
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO orders (id, order_code, user_id, event_id, category_id, event_title, artist, venue, date, category_name, quantity, total_price, promo_code, discount_amount, user_name, user_email, qr_code, seat_numbers, attendee_names, checked_in_seats, status, payment_method, payment_account, payment_account_holder, payment_status, paid_at, payment_expired_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, '', $20, $21, $22, $23, $24, $25, $26, $27)
	`, orderID, orderCode, authenticatedUserID, eventID, catID, evtTitle, evtArtist, evtVenue, dateFull, catName, req.Quantity, totalPrice, appliedPromoCode, discountAmount, req.UserName, req.UserEmail, qrCode, seatNumbersStr, attendeeNamesJSON, initialStatus, paymentMethod, paymentAccount, paymentAccountHolder, initialPaymentStatus, initialPaidAt, paymentExpiredAt, now)
	if err != nil {
		return nil, fmt.Errorf("gagal membuat data pesanan tiket: %w", err)
	}

	if initialStatus == "ISSUED" && authenticatedUserID != "" && models.IsEWalletPaymentMethod(paymentMethod) && paymentAccount != "" {
		// Simpan akun e-wallet pembayaran sebagai preferensi refund default anggota hanya saat pesanan langsung terbit
		_, _ = tx.ExecContext(ctx, `
			UPDATE users
			SET default_refund_bank = $1, default_refund_account = $2, default_refund_holder = $3, updated_at = NOW()
			WHERE id = $4
		`, models.FormatPaymentMethodLabel(paymentMethod), paymentAccount, paymentAccountHolder, authenticatedUserID)
	}

	if appliedPromoID != "" && authenticatedUserID != "" {
		usageID := "upu-" + uuid.New().String()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO user_promo_usages (id, promotion_id, user_id, order_id)
			VALUES ($1, $2, $3, $4)
		`, usageID, appliedPromoID, authenticatedUserID, orderID)
		if err != nil {
			var pqErr *pq.Error
			if errors.As(err, &pqErr) && pqErr.Code == "23505" {
				return nil, ErrPromoAlreadyUsed
			}
			return nil, fmt.Errorf("gagal mencatat pemakaian kode promo: %w", err)
		}
	}

	if len(assignedSeatIDs) > 0 {
		_, err = tx.ExecContext(ctx, `
			UPDATE seats
			SET status = 'BOOKED', order_id = $1
			WHERE id = ANY($2)
		`, orderID, pq.Array(assignedSeatIDs))
		if err != nil {
			return nil, fmt.Errorf("gagal menandai kursi terpesan: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal konfirmasi transaksi pesanan tiket: %w", err)
	}

	orderRecord := &models.OrderRecord{
		ID:             orderID,
		OrderCode:      orderCode,
		UserID:         authenticatedUserID,
		EventID:        eventID,
		EventTitle:     evtTitle,
		Artist:         evtArtist,
		Venue:          evtVenue,
		Date:           dateFull,
		OpenGate:       evtOpenGate,
		EventTime:      evtTime,
		VenueAddress:   evtAddress,
		CategoryName:   catName,
		Quantity:       req.Quantity,
		TotalPrice:     totalPrice,
		PromoCode:      appliedPromoCode,
		DiscountAmount: discountAmount,
		UserName:       req.UserName,
		UserEmail:      req.UserEmail,
		QRCode:         qrCode,
		SeatNumbers:    seatNumbersStr,
		AttendeeNames:  attendeeNamesJSON,
		Status:               initialStatus,
		PaymentMethod:        paymentMethod,
		PaymentAccount:       paymentAccount,
		PaymentAccountHolder: paymentAccountHolder,
		PaymentStatus:        initialPaymentStatus,
		PaidAt:               initialPaidAt,
		CreatedAt:            now,
	}
	if initialStatus == "PENDING_PAYMENT" {
		orderRecord.PaymentExpiredAt = &defaultExpiry
	}
	models.BuildOrderTickets(orderRecord)
	return orderRecord, nil
}

const orderWithEventSelect = `
	SELECT o.id, o.order_code, COALESCE(o.user_id, ''), o.event_id, COALESCE(e.status, 'SCHEDULED'), o.event_title, o.artist, o.venue, o.date,
	       COALESCE(e.open_gate, ''), COALESCE(e.time, ''), COALESCE(e.address, ''),
	       o.category_name, o.quantity, o.total_price, COALESCE(o.promo_code, ''), COALESCE(o.discount_amount, 0), o.user_name, o.user_email, o.qr_code, COALESCE(o.seat_numbers, ''),
	       COALESCE(o.attendee_names, ''), COALESCE(o.checked_in_seats, ''), o.status,
	       COALESCE(o.payment_method, 'SANDBOX_PAYMENT'), COALESCE(o.payment_account, ''), COALESCE(o.payment_account_holder, ''),
	       COALESCE(o.snap_token, ''), COALESCE(o.snap_redirect_url, ''), COALESCE(o.midtrans_transaction_id, ''),
	       COALESCE(o.midtrans_payment_type, ''), COALESCE(o.payment_status, ''), o.paid_at, o.payment_expired_at,
	       o.created_at
	FROM orders o
	LEFT JOIN events e ON o.event_id = e.id
`

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanOrderWithEvent(scanner rowScanner) (models.OrderRecord, error) {
	var record models.OrderRecord
	var paidAt, expiredAt sql.NullTime
	err := scanner.Scan(
		&record.ID, &record.OrderCode, &record.UserID, &record.EventID, &record.EventStatus, &record.EventTitle,
		&record.Artist, &record.Venue, &record.Date, &record.OpenGate, &record.EventTime, &record.VenueAddress,
		&record.CategoryName, &record.Quantity, &record.TotalPrice, &record.PromoCode, &record.DiscountAmount, &record.UserName, &record.UserEmail,
		&record.QRCode, &record.SeatNumbers, &record.AttendeeNames, &record.CheckedInSeats, &record.Status,
		&record.PaymentMethod, &record.PaymentAccount, &record.PaymentAccountHolder,
		&record.SnapToken, &record.SnapRedirectURL, &record.MidtransTransactionID,
		&record.MidtransPaymentType, &record.PaymentStatus, &paidAt, &expiredAt,
		&record.CreatedAt,
	)
	if err == nil {
		if paidAt.Valid {
			t := paidAt.Time
			record.PaidAt = &t
		}
		if expiredAt.Valid {
			t := expiredAt.Time
			record.PaymentExpiredAt = &t
		}
		models.BuildOrderTickets(&record)
	}
	return record, err
}

func parseTicketLookupCode(raw string) (cleanCode, baseOrderCode, targetSeat string) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToUpper(trimmed), "QR-") {
		trimmed = strings.TrimSpace(trimmed[3:])
	}
	cleanCode = trimmed
	if strings.HasPrefix(strings.ToUpper(cleanCode), "SYM-") && len(cleanCode) > 4 {
		rest := cleanCode[4:]
		if idx2 := strings.Index(rest, "-"); idx2 > 0 && idx2+1 < len(rest) {
			baseOrderCode = cleanCode[:4+idx2]
			targetSeat = strings.ToUpper(strings.TrimSpace(rest[idx2+1:]))
		}
	}
	return cleanCode, baseOrderCode, targetSeat
}

func (r *orderRepository) GetOrderByCode(ctx context.Context, code string) (*models.OrderRecord, error) {
	cleanRaw := strings.TrimSpace(code)
	cleanCode, baseOrderCode, _ := parseTicketLookupCode(cleanRaw)

	record, err := scanOrderWithEvent(r.db.QueryRowContext(ctx, orderWithEventSelect+`
		WHERE LOWER(o.order_code) = LOWER($1)
		   OR LOWER(o.order_code) = LOWER($2)
		   OR LOWER(o.qr_code) = LOWER($3)
		   OR ($4 <> '' AND LOWER(o.order_code) = LOWER($4))
	`, cleanRaw, cleanCode, cleanRaw, baseOrderCode))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data pesanan tiket: %w", err)
	}

	return &record, nil
}

func (r *orderRepository) GetOrderByID(ctx context.Context, id string) (*models.OrderRecord, error) {
	record, err := scanOrderWithEvent(r.db.QueryRowContext(ctx, orderWithEventSelect+`
		WHERE o.id = $1
	`, id))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data pesanan tiket: %w", err)
	}

	return &record, nil
}

func (r *orderRepository) LookupTicketByCode(ctx context.Context, code string) (*models.OrderRecord, error) {
	return r.GetOrderByCode(ctx, code)
}

func (r *orderRepository) CheckInTicket(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
	cleanCode, baseOrderCode, targetSeat := parseTicketLookupCode(orderCode)
	if cleanCode == "" {
		return nil, ErrNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi check-in tiket: %w", err)
	}
	defer tx.Rollback()

	// Penguncian baris FOR UPDATE OF o memastikan atomisitas status tiket tanpa mengunci baris tabel events yang dapat menimbulkan lock contention
	var record models.OrderRecord
	var evtClosed bool
	var evtOpenGate, evtTime, evtStatus string
	var rawEventDateTime sql.NullTime

	err = tx.QueryRowContext(ctx, `
		SELECT o.id, o.order_code, COALESCE(o.user_id, ''), o.event_id, o.event_title, o.artist, o.venue, o.date,
		       o.category_name, o.quantity, o.total_price, o.user_name, o.user_email, o.qr_code, COALESCE(o.seat_numbers, ''),
		       COALESCE(o.attendee_names, ''), COALESCE(o.checked_in_seats, ''), o.status,
		       COALESCE(o.payment_method, 'SANDBOX_PAYMENT'), o.created_at,
		       e.is_closed, COALESCE(e.open_gate, ''), COALESCE(e.time, ''), COALESCE(e.status, 'SCHEDULED'), e.event_date_time
		FROM orders o
		JOIN events e ON o.event_id = e.id
		WHERE LOWER(o.order_code) = LOWER($1) OR ($2 <> '' AND LOWER(o.order_code) = LOWER($2))
		FOR UPDATE OF o
	`, cleanCode, baseOrderCode).Scan(
		&record.ID, &record.OrderCode, &record.UserID, &record.EventID, &record.EventTitle,
		&record.Artist, &record.Venue, &record.Date,
		&record.CategoryName, &record.Quantity, &record.TotalPrice,
		&record.UserName, &record.UserEmail, &record.QRCode, &record.SeatNumbers,
		&record.AttendeeNames, &record.CheckedInSeats, &record.Status,
		&record.PaymentMethod, &record.CreatedAt,
		&evtClosed, &evtOpenGate, &evtTime, &evtStatus, &rawEventDateTime,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal memverifikasi data tiket: %w", err)
	}

	record.EventStatus = evtStatus
	if strings.EqualFold(evtStatus, "CANCELLED") {
		return nil, ErrEventCancelled
	}

	record.OpenGate = evtOpenGate
	record.EventTime = evtTime

	var orderCheckedInAt sql.NullTime
	var rawSeatCheckins string
	_ = tx.QueryRowContext(ctx, `
		SELECT checked_in_at, COALESCE(seat_checkins, '')
		FROM orders
		WHERE id = $1
	`, record.ID).Scan(&orderCheckedInAt, &rawSeatCheckins)
	seatCheckinsMap := models.ParseSeatCheckins(rawSeatCheckins)

	populateAlreadyUsedDetails := func(seat string) {
		models.BuildOrderTickets(&record)
		cleanSeat := strings.TrimSpace(seat)
		if cleanSeat != "" {
			record.CheckedInSeat = cleanSeat
			record.CheckedInAttendee = models.ResolveTicketAttendee(&record, cleanSeat)
			if tsRaw, ok := seatCheckinsMap[strings.ToUpper(cleanSeat)]; ok {
				if parsed, parseErr := time.Parse(time.RFC3339, tsRaw); parseErr == nil {
					record.CheckedInAt = &parsed
				}
			}
		} else {
			record.CheckedInSeat = record.SeatNumbers
			record.CheckedInAttendee = record.UserName
		}
		if record.CheckedInAt == nil && orderCheckedInAt.Valid && !orderCheckedInAt.Time.IsZero() {
			ts := orderCheckedInAt.Time
			record.CheckedInAt = &ts
		}
	}

	switch strings.ToUpper(strings.TrimSpace(record.Status)) {
	case "CHECKED_IN":
		populateAlreadyUsedDetails(targetSeat)
		return &record, ErrTicketAlreadyUsed
	case "REFUNDED", "REFUND_REQUESTED", "CANCELLED":
		return nil, ErrTicketInvalid
	case "ISSUED", "VERIFIED", "REMINDED":
	default:
		return nil, ErrTicketNotIssued
	}

	// Penutupan penjualan (is_closed) hanya memblokir pemesanan baru, bukan check-in tiket yang sudah sah
	_ = evtClosed

	var eventDateTime time.Time
	if rawEventDateTime.Valid && !rawEventDateTime.Time.IsZero() {
		eventDateTime = rawEventDateTime.Time
	} else if dt, parseErr := utils.ParseConcertDateTime(record.Date, evtTime); parseErr == nil && !dt.IsZero() {
		eventDateTime = dt
	}

	var openGateTime time.Time
	if strings.TrimSpace(evtOpenGate) != "" {
		if ogt, parseErr := utils.ParseOpenGateDateTime(record.Date, evtOpenGate); parseErr == nil && !ogt.IsZero() {
			openGateTime = ogt
		} else if !eventDateTime.IsZero() {
			if mins, ok := utils.ParseTimeToMinutes(evtOpenGate); ok {
				y, m, d := eventDateTime.Date()
				openGateTime = time.Date(y, m, d, mins/60, mins%60, 0, 0, eventDateTime.Location())
			}
		}
	}
	if openGateTime.IsZero() && !eventDateTime.IsZero() {
		openGateTime = eventDateTime
	}
	if eventDateTime.IsZero() && !openGateTime.IsZero() {
		eventDateTime = openGateTime
	}

	now := time.Now()
	allowFuture := bypassOpenGate || strings.EqualFold(strings.TrimSpace(os.Getenv("ALLOW_FUTURE_CHECKIN")), "true")
	if !allowFuture && !openGateTime.IsZero() && now.Before(openGateTime) {
		return nil, ErrEventNotStarted
	}

	if !eventDateTime.IsZero() && now.After(eventDateTime.Add(6 * time.Hour)) {
		return nil, ErrEventExpired
	}

	isSubSeatScan := targetSeat != "" && !strings.EqualFold(record.OrderCode, cleanCode) && strings.EqualFold(record.OrderCode, baseOrderCode)
	orderSeats := models.ParseCommaList(record.SeatNumbers)
	checkedSeats := models.ParseCommaList(record.CheckedInSeats)

	if isSubSeatScan {
		if len(orderSeats) == 0 {
			return nil, ErrNotFound
		}
		matchedSeat := ""
		for _, s := range orderSeats {
			if strings.EqualFold(s, targetSeat) {
				matchedSeat = s
				break
			}
		}
		if matchedSeat == "" {
			return nil, ErrNotFound
		}
		for _, cs := range checkedSeats {
			if strings.EqualFold(cs, matchedSeat) {
				populateAlreadyUsedDetails(matchedSeat)
				return &record, ErrTicketAlreadyUsed
			}
		}
		checkedSeats = append(checkedSeats, matchedSeat)
		record.CheckedInSeats = strings.Join(checkedSeats, ", ")
		nowUTC := time.Now().UTC()
		seatCheckinsMap[strings.ToUpper(matchedSeat)] = nowUTC.Format(time.RFC3339)
		encodedSeatCheckins := models.EncodeSeatCheckins(seatCheckinsMap)
		record.CheckedInSeat = matchedSeat
		record.CheckedInAttendee = models.ResolveTicketAttendee(&record, matchedSeat)
		record.CheckedInAt = &nowUTC

		checkedMap := make(map[string]bool, len(checkedSeats))
		for _, cs := range checkedSeats {
			checkedMap[strings.ToUpper(cs)] = true
		}
		allEntered := true
		for _, s := range orderSeats {
			if !checkedMap[strings.ToUpper(s)] {
				allEntered = false
				break
			}
		}

		if allEntered {
			_, err = tx.ExecContext(ctx, "UPDATE orders SET status = 'CHECKED_IN', checked_in_seats = $1, seat_checkins = $2, checked_in_at = COALESCE(checked_in_at, $3) WHERE id = $4", record.CheckedInSeats, encodedSeatCheckins, nowUTC, record.ID)
			if err == nil {
				record.Status = "CHECKED_IN"
			}
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE orders SET checked_in_seats = $1, seat_checkins = $2, checked_in_at = COALESCE(checked_in_at, $3) WHERE id = $4", record.CheckedInSeats, encodedSeatCheckins, nowUTC, record.ID)
		}
	} else {
		nowUTC := time.Now().UTC()
		for _, s := range orderSeats {
			key := strings.ToUpper(strings.TrimSpace(s))
			if key != "" && seatCheckinsMap[key] == "" {
				seatCheckinsMap[key] = nowUTC.Format(time.RFC3339)
			}
		}
		encodedSeatCheckins := models.EncodeSeatCheckins(seatCheckinsMap)
		record.CheckedInSeats = record.SeatNumbers
		record.CheckedInSeat = record.SeatNumbers
		record.CheckedInAttendee = record.UserName
		record.CheckedInAt = &nowUTC
		_, err = tx.ExecContext(ctx, "UPDATE orders SET status = 'CHECKED_IN', checked_in_seats = $1, seat_checkins = $2, checked_in_at = COALESCE(checked_in_at, $3) WHERE id = $4", record.CheckedInSeats, encodedSeatCheckins, nowUTC, record.ID)
		if err == nil {
			record.Status = "CHECKED_IN"
		}
	}
	if err != nil {
		return nil, fmt.Errorf("gagal memperbarui status check-in tiket: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal menyelesaikan transaksi check-in tiket: %w", err)
	}

	models.BuildOrderTickets(&record)
	return &record, nil
}

func (r *orderRepository) RevertCheckIn(ctx context.Context, orderCode string) (*models.OrderRecord, error) {
	_, baseOrderCode, _ := parseTicketLookupCode(orderCode)
	lookupCode := strings.TrimSpace(baseOrderCode)
	if lookupCode == "" {
		lookupCode = strings.TrimSpace(orderCode)
	}
	if lookupCode == "" {
		return nil, ErrNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pembatalan check-in: %w", err)
	}
	defer tx.Rollback()

	var orderID, currentStatus, checkedInSeats string
	err = tx.QueryRowContext(ctx, `
		SELECT id, status, COALESCE(checked_in_seats, '')
		FROM orders
		WHERE LOWER(order_code) = LOWER($1)
		FOR UPDATE
	`, lookupCode).Scan(&orderID, &currentStatus, &checkedInSeats)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal memeriksa status check-in tiket: %w", err)
	}

	normStatus := strings.ToUpper(strings.TrimSpace(currentStatus))
	if normStatus != "CHECKED_IN" && strings.TrimSpace(checkedInSeats) == "" {
		return nil, ErrTicketNotCheckedIn
	}
	if normStatus == "REFUNDED" || normStatus == "CANCELLED" || normStatus == "EXPIRED" {
		return nil, ErrTicketInvalid
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE orders
		SET status = 'ISSUED',
		    checked_in_seats = '',
		    seat_checkins = '',
		    checked_in_at = NULL
		WHERE id = $1
	`, orderID); err != nil {
		return nil, fmt.Errorf("gagal membatalkan status check-in tiket: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal menyimpan pembatalan check-in: %w", err)
	}

	return r.GetOrderByID(ctx, orderID)
}

func (r *orderRepository) CancelPendingOrder(ctx context.Context, orderCode, userID, guestEmail string) (*models.OrderRecord, error) {
	cleanCode := strings.TrimSpace(orderCode)
	if cleanCode == "" {
		return nil, ErrNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pembatalan pesanan: %w", err)
	}
	defer tx.Rollback()

	var (
		orderID, currentStatus, eventID, categoryName, promoCode string
		orderUserID, orderEmail                                  string
		quantity                                                 int
	)
	err = tx.QueryRowContext(ctx, `
		SELECT id, status, event_id, category_name, quantity, COALESCE(promo_code, ''),
		       COALESCE(user_id, ''), COALESCE(user_email, '')
		FROM orders
		WHERE LOWER(order_code) = LOWER($1)
		FOR UPDATE
	`, cleanCode).Scan(&orderID, &currentStatus, &eventID, &categoryName, &quantity, &promoCode, &orderUserID, &orderEmail)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengunci data pesanan: %w", err)
	}

	cleanUserID := strings.TrimSpace(userID)
	cleanGuestEmail := strings.TrimSpace(guestEmail)
	ownsByUser := cleanUserID != "" && (orderUserID == cleanUserID || (cleanGuestEmail != "" && strings.EqualFold(orderEmail, cleanGuestEmail)))
	// Pesanan milik akun terdaftar tidak boleh dibatalkan oleh guest tanpa login hanya dengan menebak email
	ownsByGuestEmail := cleanUserID == "" && strings.TrimSpace(orderUserID) == "" && cleanGuestEmail != "" && strings.EqualFold(orderEmail, cleanGuestEmail)
	if !ownsByUser && !ownsByGuestEmail {
		return nil, ErrOrderNotOwned
	}

	if !strings.EqualFold(strings.TrimSpace(currentStatus), "PENDING_PAYMENT") {
		return nil, ErrOrderCannotBeCancelled
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE orders
		SET status = 'CANCELLED', payment_status = 'cancel'
		WHERE id = $1
	`, orderID); err != nil {
		return nil, fmt.Errorf("gagal membatalkan pesanan: %w", err)
	}

	if err := releaseOrderInventoryTx(ctx, tx, orderID, eventID, categoryName, quantity, promoCode); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal mengonfirmasi pembatalan pesanan: %w", err)
	}

	return r.GetOrderByID(ctx, orderID)
}

func (r *orderRepository) UpdateAttendeeNames(ctx context.Context, orderCode, userID, attendeeNames string) (*models.OrderRecord, error) {
	cleanCode := strings.TrimSpace(orderCode)
	if cleanCode == "" {
		return nil, ErrNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pembaruan nama pemegang tiket: %w", err)
	}
	defer tx.Rollback()

	var orderID, currentStatus, orderUserID, checkedInSeats string
	err = tx.QueryRowContext(ctx, `
		SELECT id, status, COALESCE(user_id, ''), COALESCE(checked_in_seats, '')
		FROM orders
		WHERE LOWER(order_code) = LOWER($1)
		FOR UPDATE
	`, cleanCode).Scan(&orderID, &currentStatus, &orderUserID, &checkedInSeats)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data pesanan: %w", err)
	}

	if strings.TrimSpace(userID) == "" || orderUserID != strings.TrimSpace(userID) {
		return nil, ErrOrderNotOwned
	}

	normStatus := strings.ToUpper(strings.TrimSpace(currentStatus))
	if normStatus == "CHECKED_IN" || strings.TrimSpace(checkedInSeats) != "" {
		return nil, fmt.Errorf("%w: nama pemegang tiket tidak dapat diubah setelah check-in", ErrInvalidOrderStatusTransition)
	}
	if normStatus != "ISSUED" && normStatus != "VERIFIED" && normStatus != "REMINDED" && normStatus != "PENDING_PAYMENT" {
		return nil, fmt.Errorf("%w: nama pemegang tiket tidak dapat diubah untuk pesanan berstatus %s", ErrInvalidOrderStatusTransition, normStatus)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE orders SET attendee_names = $1 WHERE id = $2
	`, strings.TrimSpace(attendeeNames), orderID); err != nil {
		return nil, fmt.Errorf("gagal memperbarui nama pemegang tiket: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal menyimpan perubahan nama pemegang tiket: %w", err)
	}

	return r.GetOrderByID(ctx, orderID)
}

func (r *orderRepository) GetUserOrders(ctx context.Context, userID, userEmail, statusFilter string) ([]models.OrderRecord, error) {
	baseQuery := orderWithEventSelect + `
		WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2))
	`
	queryArgs := []interface{}{userID, userEmail}

	if statusFilter != "" {
		baseQuery += " AND UPPER(o.status) = UPPER($3)"
		queryArgs = append(queryArgs, statusFilter)
	}

	baseQuery += " ORDER BY o.created_at DESC"

	rows, err := r.db.QueryContext(ctx, baseQuery, queryArgs...)
	if err != nil {
		return nil, fmt.Errorf("gagal mengambil riwayat pesanan: %w", err)
	}
	defer rows.Close()

	userOrders := make([]models.OrderRecord, 0)
	for rows.Next() {
		record, err := scanOrderWithEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("gagal membaca baris pesanan: %w", err)
		}
		userOrders = append(userOrders, record)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("kesalahan iterasi baris pesanan: %w", err)
	}

	return userOrders, nil
}

func (r *orderRepository) GetUserOrderByCode(ctx context.Context, code, userID, userEmail string) (*models.OrderRecord, error) {
	record, err := scanOrderWithEvent(r.db.QueryRowContext(ctx, orderWithEventSelect+`
		WHERE LOWER(o.order_code) = LOWER($1) AND (o.user_id = $2 OR LOWER(o.user_email) = LOWER($3))
	`, code, userID, userEmail))
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil detail pesanan pengguna: %w", err)
	}

	return &record, nil
}

func (r *orderRepository) GetAllOrders(ctx context.Context, searchQuery, statusFilter string) ([]models.OrderRecord, error) {
	query := orderWithEventSelect + `
		WHERE 1=1
	`
	var queryArgs []interface{}
	argIdx := 1

	if searchQuery != "" {
		query += fmt.Sprintf(" AND (LOWER(o.order_code) LIKE $%d OR LOWER(o.user_name) LIKE $%d OR LOWER(o.user_email) LIKE $%d OR LOWER(o.event_title) LIKE $%d)", argIdx, argIdx, argIdx, argIdx)
		queryArgs = append(queryArgs, "%"+strings.ToLower(searchQuery)+"%")
		argIdx++
	}

	if statusFilter != "" {
		query += fmt.Sprintf(" AND o.status = $%d", argIdx)
		queryArgs = append(queryArgs, strings.ToUpper(statusFilter))
		argIdx++
	}

	query += " ORDER BY o.created_at DESC"

	rows, err := r.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return nil, fmt.Errorf("gagal mengambil daftar pesanan: %w", err)
	}
	defer rows.Close()

	var allOrders []models.OrderRecord
	for rows.Next() {
		record, err := scanOrderWithEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("gagal membaca baris pesanan: %w", err)
		}
		allOrders = append(allOrders, record)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("kesalahan iterasi baris daftar pesanan: %w", err)
	}

	return allOrders, nil
}

func releaseCategoryQuotaTx(ctx context.Context, tx *sql.Tx, orderID, eventID, categoryName string, quantity int) error {
	var categoryID string
	_ = tx.QueryRowContext(ctx, "SELECT COALESCE(category_id, '') FROM orders WHERE id = $1", orderID).Scan(&categoryID)
	var err error
	if strings.TrimSpace(categoryID) != "" {
		_, err = tx.ExecContext(ctx, "UPDATE ticket_categories SET remaining_quota = remaining_quota + $1 WHERE id = $2", quantity, categoryID)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE ticket_categories SET remaining_quota = remaining_quota + $1 WHERE event_id = $2 AND name = $3", quantity, eventID, categoryName)
	}
	if err != nil {
		return fmt.Errorf("gagal mengembalikan kuota kategori tiket: %w", err)
	}
	return nil
}

func releaseOrderInventoryTx(ctx context.Context, tx *sql.Tx, orderID, eventID, categoryName string, quantity int, promoCode string) error {
	if quantity > 0 {
		if err := releaseCategoryQuotaTx(ctx, tx, orderID, eventID, categoryName, quantity); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE seats
			SET status = 'AVAILABLE', order_id = NULL
			WHERE order_id = $1
		`, orderID); err != nil {
			return fmt.Errorf("gagal melepas nomor kursi pesanan: %w", err)
		}
	}

	cleanPromo := strings.ToUpper(strings.TrimSpace(promoCode))
	if cleanPromo != "" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE promotions
			SET remaining_quota = LEAST(quota, remaining_quota + 1)
			WHERE UPPER(code) = $1
		`, cleanPromo); err != nil {
			return fmt.Errorf("gagal mengembalikan kuota promo: %w", err)
		}

		if _, err := tx.ExecContext(ctx, `
			DELETE FROM user_promo_usages
			WHERE order_id = $1
		`, orderID); err != nil {
			return fmt.Errorf("gagal menghapus catatan pemakaian promo: %w", err)
		}
	}

	return nil
}

func resolveMidtransTransition(currentStatus, transactionStatus, fraudStatus string) (targetStatus string, normalizedPaymentStatus string, shouldApply bool, justIssued bool) {
	curr := strings.ToUpper(strings.TrimSpace(currentStatus))
	txStat := strings.ToLower(strings.TrimSpace(transactionStatus))
	fraud := strings.ToLower(strings.TrimSpace(fraudStatus))

	normalizedPaymentStatus = txStat
	if txStat == "capture" && fraud == "challenge" {
		normalizedPaymentStatus = "challenge"
	}

	if (curr == "CANCELLED" || curr == "EXPIRED") &&
		(txStat == "settlement" || (txStat == "capture" && (fraud == "" || fraud == "accept"))) {
		return "PAID_AFTER_CANCEL", normalizedPaymentStatus, true, false
	}

	// Pesanan yang sudah lunas, dipakai check-in, atau direfund tidak boleh ditimpa oleh notifikasi terlambat atau duplikat
	switch curr {
	case "ISSUED", "VERIFIED", "REMINDED", "CHECKED_IN", "REFUND_REQUESTED", "REFUNDED":
		return curr, normalizedPaymentStatus, false, false
	}

	switch txStat {
	case "settlement":
		if curr == "PENDING_PAYMENT" {
			return "ISSUED", "settlement", true, true
		}
		return curr, "settlement", false, false
	case "capture":
		if fraud == "" || fraud == "accept" {
			if curr == "PENDING_PAYMENT" {
				return "ISSUED", "capture", true, true
			}
			return curr, "capture", false, false
		}
		if fraud == "challenge" {
			return "PENDING_PAYMENT", "challenge", curr == "PENDING_PAYMENT", false
		}
		if curr == "PENDING_PAYMENT" {
			return "CANCELLED", "deny", true, false
		}
		return curr, "deny", false, false
	case "pending":
		return curr, "pending", curr == "PENDING_PAYMENT", false
	case "expire":
		if curr == "PENDING_PAYMENT" {
			return "EXPIRED", "expire", true, false
		}
		return curr, "expire", false, false
	case "cancel", "deny", "failure":
		if curr == "PENDING_PAYMENT" {
			return "CANCELLED", txStat, true, false
		}
		return curr, txStat, false, false
	default:
		return curr, normalizedPaymentStatus, false, false
	}
}

func validateAdminOrderStatusTransition(currentStatus, targetStatus string) error {
	curr := strings.ToUpper(strings.TrimSpace(currentStatus))
	target := strings.ToUpper(strings.TrimSpace(targetStatus))
	if target == "REMINDER" {
		target = "REMINDED"
	}
	if curr == target {
		return nil
	}

	switch curr {
	case "PENDING_PAYMENT":
		if target == "CANCELLED" || target == "EXPIRED" || target == "FAILED" {
			return nil
		}
		return fmt.Errorf("%w: pesanan PENDING_PAYMENT hanya dapat dibatalkan atau dikonfirmasi melalui sinkronisasi Midtrans", ErrInvalidOrderStatusTransition)
	case "EXPIRED", "FAILED", "REFUNDED":
		return fmt.Errorf("%w: pesanan berstatus %s tidak dapat diubah kembali menjadi %s", ErrInvalidOrderStatusTransition, curr, target)
	case "CANCELLED":
		if target == "REFUNDED" {
			return nil
		}
		return fmt.Errorf("%w: pesanan berstatus CANCELLED tidak dapat diaktifkan kembali menjadi %s", ErrInvalidOrderStatusTransition, target)
	case "REFUND_REQUESTED":
		return fmt.Errorf("%w: pesanan REFUND_REQUESTED harus diselesaikan melalui status refund", ErrInvalidOrderStatusTransition)
	case "PAID_AFTER_CANCEL":
		if target == "REFUNDED" {
			return nil
		}
		return fmt.Errorf("%w: pesanan PAID_AFTER_CANCEL hanya dapat diubah menjadi REFUNDED setelah dana dikembalikan", ErrInvalidOrderStatusTransition)
	case "CHECKED_IN":
		return fmt.Errorf("%w: pesanan yang sudah CHECKED_IN tidak dapat diubah menjadi %s", ErrInvalidOrderStatusTransition, target)
	default:
		if target == "PENDING_PAYMENT" || target == "FAILED" {
			return fmt.Errorf("%w: pesanan aktif %s tidak dapat diturunkan menjadi %s", ErrInvalidOrderStatusTransition, curr, target)
		}
		return nil
	}
}

func (r *orderRepository) UpdateOrderStatus(ctx context.Context, id, status string) error {
	normalizedTarget := strings.ToUpper(strings.TrimSpace(status))
	if normalizedTarget == "REMINDER" {
		normalizedTarget = "REMINDED"
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("gagal memulai transaksi pembaruan status pesanan: %w", err)
	}
	defer tx.Rollback()

	// Penguncian baris FOR UPDATE mencegah race condition saat transisi status berpotensi mengembalikan kuota tiket
	var currentStatus, eventID, categoryName, promoCode string
	var quantity int
	err = tx.QueryRowContext(ctx, `
		SELECT status, event_id, category_name, quantity, COALESCE(promo_code, '')
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`, id).Scan(&currentStatus, &eventID, &categoryName, &quantity, &promoCode)
	if err != nil {
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		return fmt.Errorf("gagal mengambil data pesanan untuk pembaruan status: %w", err)
	}

	if err := validateAdminOrderStatusTransition(currentStatus, normalizedTarget); err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, "UPDATE orders SET status = $1 WHERE id = $2", normalizedTarget, id)
	if err != nil {
		return fmt.Errorf("gagal memperbarui status pesanan: %w", err)
	}

	normalizedCurrent := strings.ToUpper(strings.TrimSpace(currentStatus))
	isFromActive := normalizedCurrent == "PENDING_PAYMENT" || normalizedCurrent == "ISSUED" || normalizedCurrent == "VERIFIED" || normalizedCurrent == "REMINDED"
	isToInactive := normalizedTarget == "CANCELLED" || normalizedTarget == "REFUNDED" || normalizedTarget == "EXPIRED" || normalizedTarget == "FAILED"

	if isFromActive && isToInactive {
		if err := releaseOrderInventoryTx(ctx, tx, id, eventID, categoryName, quantity, promoCode); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("gagal konfirmasi transaksi pembaruan status pesanan: %w", err)
	}

	return nil
}

func (r *orderRepository) SaveOrderSnapData(ctx context.Context, orderID, snapToken, redirectURL string, expiredAt *time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE orders
		SET snap_token = $1,
		    snap_redirect_url = $2,
		    payment_expired_at = $3
		WHERE id = $4
	`, strings.TrimSpace(snapToken), strings.TrimSpace(redirectURL), expiredAt, orderID)
	if err != nil {
		return fmt.Errorf("gagal menyimpan token pembayaran Midtrans: %w", err)
	}
	return nil
}

func (r *orderRepository) FailPendingOrder(ctx context.Context, orderID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("gagal memulai transaksi pembatalan pesanan tertunda: %w", err)
	}
	defer tx.Rollback()

	var currentStatus, eventID, categoryName, promoCode string
	var quantity int
	err = tx.QueryRowContext(ctx, `
		SELECT status, event_id, category_name, quantity, COALESCE(promo_code, '')
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`, orderID).Scan(&currentStatus, &eventID, &categoryName, &quantity, &promoCode)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("gagal mengunci pesanan tertunda: %w", err)
	}

	if strings.ToUpper(strings.TrimSpace(currentStatus)) != "PENDING_PAYMENT" {
		return nil
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE orders
		SET status = 'FAILED', payment_status = 'failure'
		WHERE id = $1
	`, orderID); err != nil {
		return fmt.Errorf("gagal menandai pesanan gagal: %w", err)
	}

	if err := releaseOrderInventoryTx(ctx, tx, orderID, eventID, categoryName, quantity, promoCode); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("gagal menyimpan kompensasi pesanan gagal: %w", err)
	}
	return nil
}

func (r *orderRepository) ProcessMidtransPaymentUpdate(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
	if notif == nil || strings.TrimSpace(notif.OrderID) == "" {
		return nil, false, ErrNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("gagal memulai transaksi pembaruan pembayaran Midtrans: %w", err)
	}
	defer tx.Rollback()

	var (
		orderID, currentStatus, eventID, categoryName, promoCode string
		userID, currentMethod, paymentAccount, accountHolder     string
		quantity                                                 int
	)
	err = tx.QueryRowContext(ctx, `
		SELECT id, status, event_id, category_name, quantity, COALESCE(promo_code, ''),
		       COALESCE(user_id, ''), COALESCE(payment_method, ''), COALESCE(payment_account, ''), COALESCE(payment_account_holder, '')
		FROM orders
		WHERE LOWER(order_code) = LOWER($1)
		FOR UPDATE
	`, strings.TrimSpace(notif.OrderID)).Scan(
		&orderID, &currentStatus, &eventID, &categoryName, &quantity, &promoCode,
		&userID, &currentMethod, &paymentAccount, &accountHolder,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrNotFound
		}
		return nil, false, fmt.Errorf("gagal mengunci data pesanan untuk notifikasi Midtrans: %w", err)
	}

	targetStatus, normalizedPayStatus, shouldApply, justIssued := resolveMidtransTransition(
		currentStatus, notif.TransactionStatus, notif.FraudStatus,
	)
	if !shouldApply {
		_ = tx.Rollback()
		existing, fetchErr := r.GetOrderByID(ctx, orderID)
		return existing, false, fetchErr
	}

	mappedMethod := models.MapMidtransPaymentMethod(notif.PaymentType, notif.PrimaryBank(), currentMethod)
	var paidAt interface{}
	if justIssued {
		paidAt = time.Now()
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE orders
		SET status = $1,
		    payment_method = $2,
		    midtrans_transaction_id = COALESCE(NULLIF($3, ''), midtrans_transaction_id),
		    midtrans_payment_type = COALESCE(NULLIF($4, ''), midtrans_payment_type),
		    payment_status = $5,
		    paid_at = COALESCE(paid_at, $6)
		WHERE id = $7
	`, targetStatus, mappedMethod, strings.TrimSpace(notif.TransactionID), strings.TrimSpace(notif.PaymentType), normalizedPayStatus, paidAt, orderID)
	if err != nil {
		return nil, false, fmt.Errorf("gagal memperbarui status pembayaran Midtrans: %w", err)
	}

	if justIssued && userID != "" && models.IsEWalletPaymentMethod(mappedMethod) && strings.TrimSpace(paymentAccount) != "" {
		_, _ = tx.ExecContext(ctx, `
			UPDATE users
			SET default_refund_bank = $1, default_refund_account = $2, default_refund_holder = $3, updated_at = NOW()
			WHERE id = $4
		`, models.FormatPaymentMethodLabel(mappedMethod), strings.TrimSpace(paymentAccount), strings.TrimSpace(accountHolder), userID)
	}

	if strings.ToUpper(strings.TrimSpace(currentStatus)) == "PENDING_PAYMENT" && (targetStatus == "EXPIRED" || targetStatus == "CANCELLED") {
		if err := releaseOrderInventoryTx(ctx, tx, orderID, eventID, categoryName, quantity, promoCode); err != nil {
			return nil, false, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("gagal konfirmasi transaksi notifikasi Midtrans: %w", err)
	}

	updatedOrder, fetchErr := r.GetOrderByID(ctx, orderID)
	if fetchErr != nil {
		return nil, justIssued, fetchErr
	}
	return updatedOrder, justIssued, nil
}

func (r *orderRepository) ExpireStalePendingOrders(ctx context.Context, gracePeriod time.Duration) (int, error) {
	codes, err := r.ExpireStalePendingOrderCodes(ctx, gracePeriod)
	return len(codes), err
}

func (r *orderRepository) ExpireStalePendingOrderCodes(ctx context.Context, gracePeriod time.Duration) ([]string, error) {
	cutoff := time.Now().Add(-gracePeriod)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pembersihan pesanan kedaluwarsa: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, order_code, event_id, category_name, quantity, COALESCE(promo_code, '')
		FROM orders
		WHERE status = 'PENDING_PAYMENT'
		  AND (
		    (payment_expired_at IS NOT NULL AND payment_expired_at < $1)
		    OR (payment_expired_at IS NULL AND created_at < $1)
		  )
		FOR UPDATE SKIP LOCKED
	`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("gagal mencari pesanan tertunda yang kedaluwarsa: %w", err)
	}

	type staleOrder struct {
		id, orderCode, eventID, categoryName, promoCode string
		quantity                                        int
	}
	var staleList []staleOrder
	for rows.Next() {
		var item staleOrder
		if err := rows.Scan(&item.id, &item.orderCode, &item.eventID, &item.categoryName, &item.quantity, &item.promoCode); err != nil {
			rows.Close()
			return nil, fmt.Errorf("gagal membaca pesanan kedaluwarsa: %w", err)
		}
		staleList = append(staleList, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("kesalahan iterasi pesanan kedaluwarsa: %w", err)
	}
	rows.Close()

	if len(staleList) == 0 {
		return nil, nil
	}

	expiredCodes := make([]string, 0, len(staleList))
	for _, item := range staleList {
		if _, err := tx.ExecContext(ctx, `
			UPDATE orders
			SET status = 'EXPIRED', payment_status = 'expire'
			WHERE id = $1
		`, item.id); err != nil {
			return nil, fmt.Errorf("gagal memperbarui pesanan kedaluwarsa %s: %w", item.id, err)
		}
		if err := releaseOrderInventoryTx(ctx, tx, item.id, item.eventID, item.categoryName, item.quantity, item.promoCode); err != nil {
			return nil, err
		}
		if strings.TrimSpace(item.orderCode) != "" {
			expiredCodes = append(expiredCodes, item.orderCode)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal konfirmasi pembersihan pesanan kedaluwarsa: %w", err)
	}

	return expiredCodes, nil
}

func (r *orderRepository) GetAdminDashboardMetrics(ctx context.Context) (*models.AdminDashboardMetrics, error) {
	metrics := &models.AdminDashboardMetrics{
		EventStats:           make([]models.EventRevenueStat, 0),
		RecentOrders:         make([]models.RecentOrderSummary, 0),
		RevenueTimeline:      make([]models.TimelineStat, 6),
		CategoryDistribution: make([]models.CategoryStat, 0),
	}

	// Agregasi single-pass pada tabel orders memanfaatkan indeks komposit idx_orders_status untuk efisiensi eksekusi
	err := r.db.QueryRowContext(ctx, `
		SELECT 
			COALESCE(SUM(total_price), 0),
			COALESCE(SUM(quantity), 0),
			COUNT(*)
		FROM orders
		WHERE status IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
	`).Scan(&metrics.TotalRevenue, &metrics.TicketsSold, &metrics.TotalOrders)
	if err != nil {
		return nil, fmt.Errorf("gagal mengagregasi ringkasan pesanan: %w", err)
	}

	err = r.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(remaining_quota), 0) FROM ticket_categories").Scan(&metrics.RemainingQuota)
	if err != nil {
		return nil, fmt.Errorf("gagal menghitung sisa kuota tiket: %w", err)
	}

	err = r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events").Scan(&metrics.TotalEvents)
	if err != nil {
		return nil, fmt.Errorf("gagal menghitung total konser: %w", err)
	}

	// Statistik pendapatan per konser
	eventRevenueRows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.title, COALESCE(SUM(o.total_price), 0) as rev, COALESCE(SUM(o.quantity), 0) as sold
		FROM events e
		LEFT JOIN orders o ON e.id = o.event_id AND o.status IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
		GROUP BY e.id, e.title
		ORDER BY rev DESC
	`)
	if err == nil {
		defer eventRevenueRows.Close()
		for eventRevenueRows.Next() {
			var item models.EventRevenueStat
			if err := eventRevenueRows.Scan(&item.EventID, &item.Title, &item.Revenue, &item.TicketsSold); err == nil {
				metrics.EventStats = append(metrics.EventStats, item)
			}
		}
	}

	// Timeline pendapatan 6 bulan kalender terakhir dengan inisialisasi default 0
	currentTime := time.Now()
	firstOfCurrentMonth := time.Date(currentTime.Year(), currentTime.Month(), 1, 0, 0, 0, 0, currentTime.Location())
	for i := 5; i >= 0; i-- {
		targetMonthTime := firstOfCurrentMonth.AddDate(0, -i, 0)
		metrics.RevenueTimeline[5-i] = models.TimelineStat{
			Month:   targetMonthTime.Format("Jan 2006"),
			Revenue: 0,
			Tickets: 0,
		}
	}

	timelineRows, err := r.db.QueryContext(ctx, `
		SELECT 
			TO_CHAR(DATE_TRUNC('month', created_at), 'Mon YYYY') as month,
			COALESCE(SUM(total_price), 0) as revenue,
			COALESCE(SUM(quantity), 0) as tickets
		FROM orders
		WHERE status IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
		  AND created_at >= DATE_TRUNC('month', NOW()) - INTERVAL '5 months'
		GROUP BY DATE_TRUNC('month', created_at)
		ORDER BY DATE_TRUNC('month', created_at) ASC
	`)
	if err == nil {
		defer timelineRows.Close()
		for timelineRows.Next() {
			var item models.TimelineStat
			if err := timelineRows.Scan(&item.Month, &item.Revenue, &item.Tickets); err == nil {
				for idx := range metrics.RevenueTimeline {
					if strings.EqualFold(metrics.RevenueTimeline[idx].Month, item.Month) {
						metrics.RevenueTimeline[idx].Revenue = item.Revenue
						metrics.RevenueTimeline[idx].Tickets = item.Tickets
						break
					}
				}
			}
		}
	}

	// Distribusi kategori tiket terjual
	catRows, err := r.db.QueryContext(ctx, `
		SELECT 
			category_name, 
			COALESCE(SUM(total_price), 0) as total_val
		FROM orders
		WHERE status IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN')
		GROUP BY category_name
		ORDER BY total_val DESC
	`)
	if err == nil {
		defer catRows.Close()
		for catRows.Next() {
			var item models.CategoryStat
			if err := catRows.Scan(&item.Name, &item.Value); err == nil {
				metrics.CategoryDistribution = append(metrics.CategoryDistribution, item)
			}
		}
	}

	// 5 pesanan terbaru
	recentRows, err := r.db.QueryContext(ctx, `
		SELECT id, order_code, event_title, quantity, total_price, user_name, status, created_at
		FROM orders
		ORDER BY created_at DESC
		LIMIT 5
	`)
	if err == nil {
		defer recentRows.Close()
		for recentRows.Next() {
			var item models.RecentOrderSummary
			if err := recentRows.Scan(&item.ID, &item.OrderCode, &item.EventTitle, &item.Quantity, &item.TotalPrice, &item.UserName, &item.Status, &item.CreatedAt); err == nil {
				metrics.RecentOrders = append(metrics.RecentOrders, item)
			}
		}
	}

	return metrics, nil
}

func (r *orderRepository) GetUserDashboardSummary(ctx context.Context, userID, userEmail string) (*models.UserDashboardSummary, error) {
	var summary models.UserDashboardSummary

	err := r.db.QueryRowContext(ctx, `
		SELECT
			COALESCE((SELECT SUM(o.quantity) FROM orders o WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2)) AND UPPER(o.status) NOT IN ('REFUNDED', 'CANCELLED')), 0),
			COALESCE((SELECT COUNT(*) FROM orders o JOIN events e ON e.id = o.event_id WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2)) AND UPPER(o.status) IN ('ISSUED', 'VERIFIED', 'REMINDED') AND e.event_date_time > NOW()), 0),
			COALESCE((SELECT COUNT(*) FROM orders o JOIN events e ON e.id = o.event_id WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2)) AND UPPER(o.status) IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN') AND e.event_date_time <= NOW()), 0),
			COALESCE((SELECT COUNT(*) FROM refund_requests WHERE LOWER(user_email) = LOWER($2) AND UPPER(status) = 'PENDING'), 0)
	`, userID, userEmail).Scan(
		&summary.TotalTicketsBought,
		&summary.UpcomingEventsCount,
		&summary.PastEventsCount,
		&summary.ActiveRefundsCount,
	)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("gagal mengambil ringkasan akun pengguna: %w", err)
	}

	return &summary, nil
}

func (r *orderRepository) GetAttendanceSummary(ctx context.Context, eventID string) (*models.GateAttendanceSummary, error) {
	var totalIssued int
	var totalCheckedIn int

	cleanEventID := strings.TrimSpace(eventID)
	err := r.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN UPPER(status) IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN') THEN quantity ELSE 0 END), 0),
			COALESCE(SUM(
				CASE
					WHEN UPPER(status) = 'CHECKED_IN' THEN quantity
					WHEN COALESCE(TRIM(checked_in_seats), '') <> '' THEN array_length(string_to_array(TRIM(checked_in_seats), ','), 1)
					ELSE 0
				END
			), 0)
		FROM orders
		WHERE ($1 = '' OR event_id = $1)
	`, cleanEventID).Scan(&totalIssued, &totalCheckedIn)
	if err != nil {
		return nil, fmt.Errorf("gagal menghitung ringkasan kehadiran gate: %w", err)
	}

	remaining := totalIssued - totalCheckedIn
	if remaining < 0 {
		remaining = 0
	}

	percentage := 0.0
	if totalIssued > 0 {
		percentage = math.Round((float64(totalCheckedIn)/float64(totalIssued))*1000) / 10
	}

	return &models.GateAttendanceSummary{
		TotalTicketsIssued: totalIssued,
		TotalCheckedIn:     totalCheckedIn,
		RemainingCheckIn:   remaining,
		CheckInPercentage:  percentage,
	}, nil
}
