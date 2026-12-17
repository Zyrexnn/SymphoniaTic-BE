package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/google/uuid"
)

type refundRepository struct {
	db *sql.DB
}

func NewRefundRepository(db *sql.DB) RefundRepository {
	return &refundRepository{db: db}
}

func (r *refundRepository) RequestRefundOTP(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
	var existingRefundID string
	var inCooldown bool

	// Memeriksa keberadaan permohonan refund sebelumnya serta mengecek cooldown 60 detik untuk mencegah spam OTP
	err := r.db.QueryRowContext(ctx, `
		SELECT id, COALESCE(updated_at > NOW() - INTERVAL '60 seconds', false) AS in_cooldown
		FROM refund_requests
		WHERE order_id = $1
	`, orderID).Scan(&existingRefundID, &inCooldown)

	if errors.Is(err, sql.ErrNoRows) {
		refundID := "rf-" + uuid.New().String()
		_, err = r.db.ExecContext(ctx, `
			INSERT INTO refund_requests (id, order_id, order_code, user_email, bank_name, account_number, account_holder, reason, refund_amount, status, otp_code, otp_expires_at, attempts, created_at, updated_at)
			VALUES ($1, $2, $3, $4, '', '', '', '', $5, 'OTP_SENT', $6, $7, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		`, refundID, orderID, orderCode, userEmail, refundAmount, otpCode, expiresAt)
		if err != nil {
			return fmt.Errorf("gagal membuat permintaan refund baru: %w", err)
		}
		return nil
	} else if err != nil {
		return fmt.Errorf("gagal memeriksa data refund: %w", err)
	}

	if inCooldown {
		return ErrOTPCooldown
	}

	// Me-reset hitungan percobaan ke 0 dan menerbitkan OTP baru beserta waktu kedaluwarsa baru
	_, err = r.db.ExecContext(ctx, `
		UPDATE refund_requests
		SET otp_code = $1, otp_expires_at = $2, attempts = 0, status = 'OTP_SENT', updated_at = CURRENT_TIMESTAMP
		WHERE id = $3
	`, otpCode, expiresAt, existingRefundID)
	if err != nil {
		return fmt.Errorf("gagal memperbarui kode OTP refund: %w", err)
	}

	return nil
}

func (r *refundRepository) GetRefundByOrderCode(ctx context.Context, orderCode string) (*models.RefundRequestRecord, error) {
	var record models.RefundRequestRecord
	err := r.db.QueryRowContext(ctx, `
		SELECT r.id, r.order_id, r.order_code, r.user_email, r.bank_name, r.account_number, r.account_holder,
		       COALESCE(r.reason, ''), r.refund_amount, r.status, COALESCE(r.admin_note, ''), r.created_at, r.updated_at,
		       COALESCE(o.event_title, ''), COALESCE(o.category_name, ''), COALESCE(o.quantity, 0), COALESCE(o.user_name, '')
		FROM refund_requests r
		LEFT JOIN orders o ON o.id = r.order_id
		WHERE UPPER(r.order_code) = UPPER($1)
	`, orderCode).Scan(
		&record.ID, &record.OrderID, &record.OrderCode, &record.UserEmail, &record.BankName,
		&record.AccountNumber, &record.AccountHolder, &record.Reason, &record.RefundAmount,
		&record.Status, &record.AdminNote, &record.CreatedAt, &record.UpdatedAt,
		&record.EventTitle, &record.CategoryName, &record.Quantity, &record.UserName,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data refund: %w", err)
	}

	return &record, nil
}

func (r *refundRepository) GetRefundWithOTP(ctx context.Context, orderCode string) (*models.RefundRequestRecord, string, time.Time, error) {
	var record models.RefundRequestRecord
	var otpCode string
	var otpExpiresAt time.Time

	err := r.db.QueryRowContext(ctx, `
		SELECT id, order_id, order_code, user_email, status, COALESCE(otp_code, ''), COALESCE(otp_expires_at, '1970-01-01'::timestamptz)
		FROM refund_requests
		WHERE UPPER(order_code) = UPPER($1)
	`, orderCode).Scan(&record.ID, &record.OrderID, &record.OrderCode, &record.UserEmail, &record.Status, &otpCode, &otpExpiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", time.Time{}, ErrNotFound
		}
		return nil, "", time.Time{}, fmt.Errorf("gagal mengambil data refund dan OTP: %w", err)
	}

	return &record, otpCode, otpExpiresAt, nil
}

func (r *refundRepository) GetRefundStatus(ctx context.Context, orderCode, userEmail string) (*models.RefundRequestRecord, string, error) {
	var record models.RefundRequestRecord
	var orderStatus string

	err := r.db.QueryRowContext(ctx, `
		SELECT r.id, r.order_id, r.order_code, r.user_email, r.bank_name, r.account_number, r.account_holder, 
		       r.reason, r.refund_amount, r.status, COALESCE(r.admin_note, ''), r.created_at, r.updated_at, 
		       o.status, o.event_title, o.category_name, o.quantity, o.user_name
		FROM refund_requests r
		JOIN orders o ON o.id = r.order_id
		WHERE UPPER(r.order_code) = UPPER($1) AND LOWER(r.user_email) = LOWER($2) AND r.status != 'OTP_SENT'
	`, orderCode, userEmail).Scan(
		&record.ID, &record.OrderID, &record.OrderCode, &record.UserEmail, &record.BankName,
		&record.AccountNumber, &record.AccountHolder, &record.Reason, &record.RefundAmount,
		&record.Status, &record.AdminNote, &record.CreatedAt, &record.UpdatedAt,
		&orderStatus, &record.EventTitle, &record.CategoryName, &record.Quantity, &record.UserName,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrNotFound
		}
		return nil, "", fmt.Errorf("gagal mengambil status refund: %w", err)
	}

	return &record, orderStatus, nil
}

func (r *refundRepository) SubmitRefund(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pengajuan refund: %w", err)
	}
	defer tx.Rollback()

	var record models.RefundRequestRecord
	var storedOTP string
	var expiresAt time.Time
	var attempts int

	// Mengunci baris refund_requests dengan FOR UPDATE untuk memastikan konsistensi counter percobaan (attempts) dan validasi OTP
	err = tx.QueryRowContext(ctx, `
		SELECT id, order_id, order_code, user_email, status, 
		       COALESCE(otp_code, ''), COALESCE(otp_expires_at, '1970-01-01'::timestamptz), COALESCE(attempts, 0)
		FROM refund_requests
		WHERE UPPER(order_code) = UPPER($1)
		FOR UPDATE
	`, input.OrderCode).Scan(&record.ID, &record.OrderID, &record.OrderCode, &record.UserEmail, &record.Status, &storedOTP, &expiresAt, &attempts)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data refund dan OTP: %w", err)
	}

	if !strings.EqualFold(record.UserEmail, input.UserEmail) {
		return nil, ErrUnauthorized
	}

	var orderStatus, checkedInSeats string
	if err := tx.QueryRowContext(ctx, "SELECT status, COALESCE(checked_in_seats, '') FROM orders WHERE id = $1 FOR UPDATE", record.OrderID).Scan(&orderStatus, &checkedInSeats); err != nil {
		return nil, fmt.Errorf("gagal memverifikasi status pesanan: %w", err)
	}
	normOrderStatus := strings.ToUpper(strings.TrimSpace(orderStatus))
	if (normOrderStatus != "ISSUED" && normOrderStatus != "VERIFIED" && normOrderStatus != "REMINDED") || strings.TrimSpace(checkedInSeats) != "" {
		return nil, ErrTicketInvalid
	}

	// Membatasi toleransi kesalahan OTP maksimal 5 kali untuk mencegah serangan brute force
	if attempts >= 5 {
		_, _ = tx.ExecContext(ctx, `
			UPDATE refund_requests
			SET otp_code = NULL, updated_at = CURRENT_TIMESTAMP
			WHERE id = $1
		`, record.ID)
		_ = tx.Commit()
		return nil, ErrOTPMaxExceed
	}

	if storedOTP == "" || time.Now().After(expiresAt) {
		return nil, ErrOTPInvalid
	}

	if storedOTP != input.OTPCode {
		newAttempts := attempts + 1
		remaining := 5 - newAttempts
		if remaining <= 0 {
			_, _ = tx.ExecContext(ctx, `
				UPDATE refund_requests
				SET attempts = $1, otp_code = NULL, updated_at = CURRENT_TIMESTAMP
				WHERE id = $2
			`, newAttempts, record.ID)
			_ = tx.Commit()
			return nil, ErrOTPMaxExceed
		}

		_, _ = tx.ExecContext(ctx, `
			UPDATE refund_requests
			SET attempts = $1, updated_at = CURRENT_TIMESTAMP
			WHERE id = $2
		`, newAttempts, record.ID)
		_ = tx.Commit()
		return nil, &ErrOTPWrongCode{RemainingAttempts: remaining}
	}

	// Menghapus nilai otp_code dan mereset attempts ke 0 setelah verifikasi berhasil guna mencegah penggunaan berulang
	_, err = tx.ExecContext(ctx, `
		UPDATE refund_requests
		SET bank_name = $1, account_number = $2, account_holder = $3, reason = $4, status = 'PENDING', otp_code = NULL, attempts = 0, updated_at = CURRENT_TIMESTAMP
		WHERE id = $5
	`, input.BankName, input.AccountNumber, input.AccountHolder, input.Reason, record.ID)
	if err != nil {
		return nil, fmt.Errorf("gagal memperbarui permohonan refund: %w", err)
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE orders
		SET status = 'REFUND_REQUESTED'
		WHERE id = $1
	`, record.OrderID)
	if err != nil {
		return nil, fmt.Errorf("gagal memperbarui status pesanan menjadi refund: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal konfirmasi transaksi pengajuan refund: %w", err)
	}

	record.BankName = input.BankName
	record.AccountNumber = input.AccountNumber
	record.AccountHolder = input.AccountHolder
	record.Reason = input.Reason
	record.Status = "PENDING"
	record.UpdatedAt = time.Now()

	return &record, nil
}

func (r *refundRepository) GetAllRefunds(ctx context.Context) ([]models.RefundRequestRecord, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT r.id, r.order_id, r.order_code, r.user_email, r.bank_name, r.account_number, r.account_holder, 
		       COALESCE(r.reason, ''), r.refund_amount, r.status, COALESCE(r.admin_note, ''), r.created_at, r.updated_at, 
		       COALESCE(o.event_title, ''), COALESCE(o.category_name, ''), COALESCE(o.quantity, 0), COALESCE(o.user_name, '')
		FROM refund_requests r
		JOIN orders o ON o.id = r.order_id
		WHERE r.status != 'OTP_SENT'
		ORDER BY r.created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("gagal mengambil seluruh daftar refund: %w", err)
	}
	defer rows.Close()

	refundList := make([]models.RefundRequestRecord, 0)
	for rows.Next() {
		var record models.RefundRequestRecord
		if err := rows.Scan(
			&record.ID, &record.OrderID, &record.OrderCode, &record.UserEmail, &record.BankName,
			&record.AccountNumber, &record.AccountHolder, &record.Reason, &record.RefundAmount,
			&record.Status, &record.AdminNote, &record.CreatedAt, &record.UpdatedAt,
			&record.EventTitle, &record.CategoryName, &record.Quantity, &record.UserName,
		); err != nil {
			return nil, fmt.Errorf("gagal membaca baris data refund: %w", err)
		}
		refundList = append(refundList, record)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("kesalahan iterasi baris refund: %w", err)
	}

	return refundList, nil
}

func (r *refundRepository) GetUserRefunds(ctx context.Context, userEmail string) ([]models.RefundRequestRecord, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT r.id, r.order_id, r.order_code, r.user_email, r.bank_name, r.account_number, 
		       r.account_holder, COALESCE(r.reason, ''), r.refund_amount, r.status, 
		       COALESCE(r.admin_note, ''), r.created_at, r.updated_at,
		       COALESCE(o.event_title, ''), COALESCE(o.category_name, ''), 
		       COALESCE(o.quantity, 0), COALESCE(o.user_name, '')
		FROM refund_requests r
		LEFT JOIN orders o ON r.order_id = o.id
		WHERE LOWER(r.user_email) = LOWER($1) AND r.status != 'OTP_SENT'
		ORDER BY r.created_at DESC
	`, userEmail)
	if err != nil {
		return nil, fmt.Errorf("gagal mengambil riwayat refund pengguna: %w", err)
	}
	defer rows.Close()

	userRefunds := make([]models.RefundRequestRecord, 0)
	for rows.Next() {
		var record models.RefundRequestRecord
		if err := rows.Scan(
			&record.ID, &record.OrderID, &record.OrderCode, &record.UserEmail, &record.BankName,
			&record.AccountNumber, &record.AccountHolder, &record.Reason, &record.RefundAmount,
			&record.Status, &record.AdminNote, &record.CreatedAt, &record.UpdatedAt,
			&record.EventTitle, &record.CategoryName, &record.Quantity, &record.UserName,
		); err != nil {
			return nil, fmt.Errorf("gagal membaca baris data refund pengguna: %w", err)
		}
		userRefunds = append(userRefunds, record)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("kesalahan iterasi baris refund pengguna: %w", err)
	}

	return userRefunds, nil
}

func releaseRefundPromoTx(ctx context.Context, tx *sql.Tx, orderID, promoCode string) error {
	cleanPromo := strings.ToUpper(strings.TrimSpace(promoCode))
	if cleanPromo == "" {
		return nil
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE promotions
		SET remaining_quota = LEAST(quota, remaining_quota + 1)
		WHERE UPPER(code) = $1
	`, cleanPromo); err != nil {
		return fmt.Errorf("gagal mengembalikan kuota promo saat refund: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM user_promo_usages
		WHERE order_id = $1
	`, orderID); err != nil {
		return fmt.Errorf("gagal menghapus catatan pemakaian promo saat refund: %w", err)
	}

	return nil
}

func validateRefundStatusTransition(currentStatus, targetStatus string) error {
	curr := strings.ToUpper(strings.TrimSpace(currentStatus))
	target := strings.ToUpper(strings.TrimSpace(targetStatus))
	switch target {
	case "APPROVED", "REJECTED":
		if curr != "PENDING" {
			return fmt.Errorf("%w: pengajuan refund berstatus %s tidak dapat diubah menjadi %s", ErrInvalidOrderStatusTransition, curr, target)
		}
		return nil
	case "COMPLETED":
		if curr != "APPROVED" && curr != "COMPLETED" {
			return fmt.Errorf("%w: pengajuan refund berstatus %s tidak dapat diubah menjadi %s", ErrInvalidOrderStatusTransition, curr, target)
		}
		return nil
	default:
		return fmt.Errorf("%w: status refund tidak valid: %s", ErrInvalidOrderStatusTransition, targetStatus)
	}
}

func (r *refundRepository) UpdateRefundStatus(ctx context.Context, refundID, newStatus, adminNote string) (*models.RefundRequestRecord, error) {
	normalizedStatus := strings.ToUpper(strings.TrimSpace(newStatus))
	if normalizedStatus != "APPROVED" && normalizedStatus != "REJECTED" && normalizedStatus != "COMPLETED" {
		return nil, fmt.Errorf("status refund tidak valid: %s", newStatus)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pembaruan status refund: %w", err)
	}
	defer tx.Rollback()

	// Mengunci baris refund_requests dan orders menggunakan FOR UPDATE untuk mencegah modifikasi konkruen status refund dan penggandaan kuota
	var orderID, orderCode, userEmail, currentStatus, categoryName, eventID, promoCode string
	var quantity int
	var amount float64

	err = tx.QueryRowContext(ctx, `
		SELECT r.order_id, r.order_code, r.user_email, r.refund_amount, r.status, o.event_id, o.category_name, o.quantity, COALESCE(o.promo_code, '')
		FROM refund_requests r
		JOIN orders o ON o.id = r.order_id
		WHERE r.id = $1
		FOR UPDATE OF r, o
	`, refundID).Scan(&orderID, &orderCode, &userEmail, &amount, &currentStatus, &eventID, &categoryName, &quantity, &promoCode)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil rincian refund: %w", err)
	}

	if err := validateRefundStatusTransition(currentStatus, normalizedStatus); err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE refund_requests
		SET status = $1, admin_note = $2, updated_at = CURRENT_TIMESTAMP
		WHERE id = $3
	`, normalizedStatus, adminNote, refundID)
	if err != nil {
		return nil, fmt.Errorf("gagal memperbarui status refund di database: %w", err)
	}

	if normalizedStatus == "APPROVED" || normalizedStatus == "COMPLETED" {
		_, err = tx.ExecContext(ctx, "UPDATE orders SET status = 'REFUNDED' WHERE id = $1", orderID)
		if err != nil {
			return nil, fmt.Errorf("gagal memperbarui status pesanan menjadi REFUNDED: %w", err)
		}

		// Pengembalian kuota tiket hanya dilakukan jika status refund bertransisi dari PENDING guna mencegah bug penggandaan kuota saat status diubah dari APPROVED ke COMPLETED
		if currentStatus == "PENDING" {
			if err := releaseCategoryQuotaTx(ctx, tx, orderID, eventID, categoryName, quantity); err != nil {
				return nil, fmt.Errorf("gagal mengembalikan kuota tiket: %w", err)
			}

			if _, err := tx.ExecContext(ctx, `
				UPDATE seats
				SET status = 'AVAILABLE', order_id = NULL
				WHERE order_id = $1
			`, orderID); err != nil {
				return nil, fmt.Errorf("gagal melepas nomor kursi pesanan refund: %w", err)
			}

			if err := releaseRefundPromoTx(ctx, tx, orderID, promoCode); err != nil {
				return nil, err
			}
		}
	} else if normalizedStatus == "REJECTED" {
		// Mengembalikan status pesanan ke ISSUED jika permohonan ditolak agar tiket tetap valid dan muncul di dashboard
		_, err = tx.ExecContext(ctx, "UPDATE orders SET status = 'ISSUED' WHERE id = $1", orderID)
		if err != nil {
			return nil, fmt.Errorf("gagal mengembalikan status pesanan ke ISSUED: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal konfirmasi transaksi perubahan status refund: %w", err)
	}

	return &models.RefundRequestRecord{
		ID:           refundID,
		OrderID:      orderID,
		OrderCode:    orderCode,
		UserEmail:    userEmail,
		RefundAmount: amount,
		Status:       normalizedStatus,
		AdminNote:    adminNote,
		CategoryName: categoryName,
		Quantity:     quantity,
		UpdatedAt:    time.Now(),
	}, nil
}

func (r *refundRepository) WithdrawRefund(ctx context.Context, orderCode, userID, guestEmail string) (*models.RefundRequestRecord, error) {
	cleanCode := strings.TrimSpace(orderCode)
	if cleanCode == "" {
		return nil, ErrNotFound
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pembatalan pengajuan refund: %w", err)
	}
	defer tx.Rollback()

	var (
		refundID, orderID, refundOrderCode, refundEmail, refundStatus string
		orderUserID, orderEmail, orderStatus                        string
		refundAmount                                                float64
	)
	err = tx.QueryRowContext(ctx, `
		SELECT r.id, r.order_id, r.order_code, r.user_email, r.refund_amount, r.status,
		       COALESCE(o.user_id, ''), COALESCE(o.user_email, ''), o.status
		FROM refund_requests r
		JOIN orders o ON o.id = r.order_id
		WHERE LOWER(r.order_code) = LOWER($1) AND r.status != 'OTP_SENT'
		ORDER BY r.created_at DESC
		LIMIT 1
		FOR UPDATE OF r, o
	`, cleanCode).Scan(&refundID, &orderID, &refundOrderCode, &refundEmail, &refundAmount, &refundStatus, &orderUserID, &orderEmail, &orderStatus)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal mengambil data pengajuan refund: %w", err)
	}

	cleanUserID := strings.TrimSpace(userID)
	cleanGuestEmail := strings.TrimSpace(guestEmail)
	ownsByUser := cleanUserID != "" && (orderUserID == cleanUserID || (cleanGuestEmail != "" && strings.EqualFold(orderEmail, cleanGuestEmail)))
	ownsByGuestEmail := cleanUserID == "" && strings.TrimSpace(orderUserID) == "" && cleanGuestEmail != "" && strings.EqualFold(orderEmail, cleanGuestEmail)
	if !ownsByUser && !ownsByGuestEmail {
		return nil, ErrOrderNotOwned
	}

	if !strings.EqualFold(strings.TrimSpace(refundStatus), "PENDING") || !strings.EqualFold(strings.TrimSpace(orderStatus), "REFUND_REQUESTED") {
		return nil, ErrRefundCannotBeWithdrawn
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE refund_requests
		SET status = 'WITHDRAWN', updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, refundID); err != nil {
		return nil, fmt.Errorf("gagal membatalkan pengajuan refund: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE orders
		SET status = 'ISSUED'
		WHERE id = $1
	`, orderID); err != nil {
		return nil, fmt.Errorf("gagal mengembalikan status tiket menjadi ISSUED: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal menyimpan pembatalan pengajuan refund: %w", err)
	}

	return &models.RefundRequestRecord{
		ID:           refundID,
		OrderID:      orderID,
		OrderCode:    refundOrderCode,
		UserEmail:    refundEmail,
		RefundAmount: refundAmount,
		Status:       "WITHDRAWN",
		UpdatedAt:    time.Now(),
	}, nil
}

func (r *refundRepository) SubmitDirectUserRefund(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal memulai transaksi pengajuan refund anggota: %w", err)
	}
	defer tx.Rollback()

	var currentOrderStatus, checkedInSeats string
	err = tx.QueryRowContext(ctx, `
		SELECT status, COALESCE(checked_in_seats, '') FROM orders WHERE id = $1 FOR UPDATE
	`, order.ID).Scan(&currentOrderStatus, &checkedInSeats)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("gagal memverifikasi status pesanan: %w", err)
	}

	upperOrderStatus := strings.ToUpper(strings.TrimSpace(currentOrderStatus))
	if upperOrderStatus == "REFUND_REQUESTED" || upperOrderStatus == "REFUNDED" {
		return nil, ErrRefundAlreadyExists
	}
	if (upperOrderStatus != "ISSUED" && upperOrderStatus != "VERIFIED" && upperOrderStatus != "REMINDED") || strings.TrimSpace(checkedInSeats) != "" {
		return nil, ErrTicketInvalid
	}

	var existingID, existingStatus string
	err = tx.QueryRowContext(ctx, `
		SELECT id, status FROM refund_requests WHERE order_id = $1 ORDER BY created_at DESC LIMIT 1 FOR UPDATE
	`, order.ID).Scan(&existingID, &existingStatus)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("gagal memeriksa pengajuan refund sebelumnya: %w", err)
	}

	now := time.Now()
	var refundID string
	if errors.Is(err, sql.ErrNoRows) {
		refundID = "rf-" + uuid.New().String()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO refund_requests (id, order_id, order_code, user_email, bank_name, account_number, account_holder, reason, refund_amount, status, otp_code, otp_expires_at, attempts, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'PENDING', NULL, NULL, 0, $10, $10)
		`, refundID, order.ID, order.OrderCode, order.UserEmail, input.BankName, input.AccountNumber, input.AccountHolder, input.Reason, order.TotalPrice, now)
		if err != nil {
			return nil, fmt.Errorf("gagal menyimpan pengajuan refund anggota: %w", err)
		}
	} else {
		upperStatus := strings.ToUpper(strings.TrimSpace(existingStatus))
		if upperStatus == "PENDING" || upperStatus == "APPROVED" || upperStatus == "COMPLETED" {
			return nil, ErrRefundAlreadyExists
		}
		refundID = existingID
		_, err = tx.ExecContext(ctx, `
			UPDATE refund_requests
			SET bank_name = $1, account_number = $2, account_holder = $3, reason = $4, refund_amount = $5, status = 'PENDING', otp_code = NULL, otp_expires_at = NULL, attempts = 0, updated_at = $6
			WHERE id = $7
		`, input.BankName, input.AccountNumber, input.AccountHolder, input.Reason, order.TotalPrice, now, refundID)
		if err != nil {
			return nil, fmt.Errorf("gagal memperbarui pengajuan refund anggota: %w", err)
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE orders SET status = 'REFUND_REQUESTED' WHERE id = $1
	`, order.ID)
	if err != nil {
		return nil, fmt.Errorf("gagal memperbarui status pesanan menjadi REFUND_REQUESTED: %w", err)
	}

	shouldSaveDefault := input.SaveAsDefault == nil || *input.SaveAsDefault
	if shouldSaveDefault && strings.TrimSpace(order.UserID) != "" {
		// Simpan rekening tujuan refund terakhir anggota agar pengajuan berikutnya otomatis terisi.
		_, _ = tx.ExecContext(ctx, `
			UPDATE users
			SET default_refund_bank = $1, default_refund_account = $2, default_refund_holder = $3, updated_at = NOW()
			WHERE id = $4
		`, input.BankName, input.AccountNumber, input.AccountHolder, order.UserID)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("gagal konfirmasi transaksi pengajuan refund anggota: %w", err)
	}

	return &models.RefundRequestRecord{
		ID:            refundID,
		OrderID:       order.ID,
		OrderCode:     order.OrderCode,
		UserEmail:     order.UserEmail,
		BankName:      input.BankName,
		AccountNumber: input.AccountNumber,
		AccountHolder: input.AccountHolder,
		Reason:        input.Reason,
		RefundAmount:  order.TotalPrice,
		Status:        "PENDING",
		EventTitle:    order.EventTitle,
		CategoryName:  order.CategoryName,
		Quantity:      order.Quantity,
		UserName:      order.UserName,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}

func (r *refundRepository) BatchRefundByEventID(ctx context.Context, eventID string) (*models.BatchRefundResult, []models.OrderRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("gagal memulai transaksi batch refund: %w", err)
	}
	defer tx.Rollback()

	var eventStatus string
	err = tx.QueryRowContext(ctx, "SELECT COALESCE(status, 'SCHEDULED') FROM events WHERE id = $1 FOR UPDATE", eventID).Scan(&eventStatus)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("gagal memeriksa status konser: %w", err)
	}
	if !strings.EqualFold(eventStatus, "CANCELLED") {
		return nil, nil, fmt.Errorf("batch refund hanya dapat dijalankan untuk konser yang sudah dibatalkan")
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT id, order_code, user_email, user_name, category_name, quantity, total_price, status, COALESCE(checked_in_seats, ''), COALESCE(promo_code, '')
		FROM orders
		WHERE event_id = $1
		FOR UPDATE
	`, eventID)
	if err != nil {
		return nil, nil, fmt.Errorf("gagal mengambil daftar pesanan konser: %w", err)
	}
	defer rows.Close()

	type orderCandidate struct {
		id             string
		orderCode      string
		userEmail      string
		userName       string
		categoryName   string
		quantity       int
		totalPrice     float64
		status         string
		checkedInSeats string
		promoCode      string
	}

	var candidates []orderCandidate
	for rows.Next() {
		var c orderCandidate
		if err := rows.Scan(&c.id, &c.orderCode, &c.userEmail, &c.userName, &c.categoryName, &c.quantity, &c.totalPrice, &c.status, &c.checkedInSeats, &c.promoCode); err != nil {
			return nil, nil, fmt.Errorf("gagal membaca data pesanan: %w", err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("kesalahan iterasi pesanan: %w", err)
	}

	result := &models.BatchRefundResult{EventID: eventID}
	processedOrders := make([]models.OrderRecord, 0)
	now := time.Now()

	for _, c := range candidates {
		norm := strings.ToUpper(strings.TrimSpace(c.status))
		if (norm != "ISSUED" && norm != "VERIFIED" && norm != "REMINDED") || strings.TrimSpace(c.checkedInSeats) != "" {
			result.SkippedCount++
			continue
		}

		// Lewati hanya jika sudah ada pengajuan refund yang masih berjalan atau sudah disetujui/selesai.
		// Pengajuan lama berstatus REJECTED atau OTP_SENT tidak menghalangi batch refund pembatalan konser.
		var activeRefundID string
		err := tx.QueryRowContext(ctx, `
			SELECT id FROM refund_requests
			WHERE order_id = $1 AND UPPER(status) IN ('PENDING', 'APPROVED', 'COMPLETED')
			LIMIT 1
		`, c.id).Scan(&activeRefundID)
		if err == nil && activeRefundID != "" {
			result.SkippedCount++
			continue
		}

		if _, err := tx.ExecContext(ctx, "DELETE FROM refund_requests WHERE order_id = $1 AND UPPER(status) = 'OTP_SENT'", c.id); err != nil {
			return nil, nil, fmt.Errorf("gagal membersihkan OTP refund tertunda untuk %s: %w", c.orderCode, err)
		}

		refundID := "ref-" + uuid.NewString()[:8]
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO refund_requests (
				id, order_id, order_code, user_email, bank_name, account_number, account_holder,
				reason, refund_amount, status, admin_note, created_at, updated_at
			) VALUES ($1, $2, $3, $4, 'TRANSFER_BANK', '-', $5, $6, $7, 'APPROVED', $8, $9, $9)
		`, refundID, c.id, c.orderCode, c.userEmail, c.userName, "Pembatalan konser oleh penyelenggara", c.totalPrice, "Batch refund otomatis pembatalan konser", now); err != nil {
			return nil, nil, fmt.Errorf("gagal membuat catatan batch refund untuk %s: %w", c.orderCode, err)
		}

		if _, err := tx.ExecContext(ctx, "UPDATE orders SET status = 'REFUNDED' WHERE id = $1", c.id); err != nil {
			return nil, nil, fmt.Errorf("gagal memperbarui status order %s menjadi REFUNDED: %w", c.orderCode, err)
		}

		if err := releaseCategoryQuotaTx(ctx, tx, c.id, eventID, c.categoryName, c.quantity); err != nil {
			return nil, nil, fmt.Errorf("gagal mengembalikan kuota tiket order %s: %w", c.orderCode, err)
		}

		if _, err := tx.ExecContext(ctx, "UPDATE seats SET status = 'AVAILABLE', order_id = NULL WHERE order_id = $1", c.id); err != nil {
			return nil, nil, fmt.Errorf("gagal membebaskan kursi order %s: %w", c.orderCode, err)
		}

		if err := releaseRefundPromoTx(ctx, tx, c.id, c.promoCode); err != nil {
			return nil, nil, err
		}

		result.ProcessedCount++
		result.TotalRefundAmount += c.totalPrice
		processedOrders = append(processedOrders, models.OrderRecord{
			ID:         c.id,
			OrderCode:  c.orderCode,
			UserEmail:  c.userEmail,
			UserName:   c.userName,
			TotalPrice: c.totalPrice,
		})
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("gagal menyimpan transaksi batch refund: %w", err)
	}

	return result, processedOrders, nil
}
