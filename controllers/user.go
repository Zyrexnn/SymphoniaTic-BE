package controllers

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/Zyrexnn/SymphoniaTic-be/database"
	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/gofiber/fiber/v2"
)

// GetUserOrders godoc
// @Summary Mengambil riwayat pesanan pengguna
// @Description Mengambil semua riwayat tiket/pesanan milik user yang sedang login.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param status query string false "Filter status pesanan (ISSUED, CHECKED_IN, REFUNDED, dll)"
// @Success 200 {object} models.APIResponse{data=[]models.OrderRecord} "Berhasil mengambil riwayat pesanan"
// @Failure 401 {object} models.APIResponse "Sesi tidak valid"
// @Router /user/orders [get]
func GetUserOrders(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)

	if authenticatedUserID == "" && authenticatedUserEmail == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi tidak valid.")
	}

	orderStatusFilter := strings.TrimSpace(ctx.Query("status"))

	baseQuery := `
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
		WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2))
	`
	queryArgs := []interface{}{authenticatedUserID, authenticatedUserEmail}

	if orderStatusFilter != "" {
		baseQuery += " AND UPPER(o.status) = UPPER($3)"
		queryArgs = append(queryArgs, orderStatusFilter)
	}

	baseQuery += " ORDER BY o.created_at DESC"

	orderRows, err := database.DB.Query(baseQuery, queryArgs...)
	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal mengambil riwayat pesanan.", err)
	}
	defer orderRows.Close()

	userOrders := make([]models.OrderRecord, 0)
	for orderRows.Next() {
		var orderRecord models.OrderRecord
		var paidAt, expiredAt sql.NullTime
		rowScanErr := orderRows.Scan(
			&orderRecord.ID, &orderRecord.OrderCode, &orderRecord.UserID, &orderRecord.EventID, &orderRecord.EventStatus, &orderRecord.EventTitle, &orderRecord.Artist, &orderRecord.Venue, &orderRecord.Date,
			&orderRecord.OpenGate, &orderRecord.EventTime, &orderRecord.VenueAddress,
			&orderRecord.CategoryName, &orderRecord.Quantity, &orderRecord.TotalPrice, &orderRecord.PromoCode, &orderRecord.DiscountAmount, &orderRecord.UserName, &orderRecord.UserEmail, &orderRecord.QRCode, &orderRecord.SeatNumbers,
			&orderRecord.AttendeeNames, &orderRecord.CheckedInSeats, &orderRecord.Status,
			&orderRecord.PaymentMethod, &orderRecord.PaymentAccount, &orderRecord.PaymentAccountHolder,
			&orderRecord.SnapToken, &orderRecord.SnapRedirectURL, &orderRecord.MidtransTransactionID,
			&orderRecord.MidtransPaymentType, &orderRecord.PaymentStatus, &paidAt, &expiredAt,
			&orderRecord.CreatedAt,
		)
		if rowScanErr != nil {
			continue
		}
		if paidAt.Valid {
			t := paidAt.Time
			orderRecord.PaidAt = &t
		}
		if expiredAt.Valid {
			t := expiredAt.Time
			orderRecord.PaymentExpiredAt = &t
		}
		models.BuildOrderTickets(&orderRecord)
		userOrders = append(userOrders, orderRecord)
	}

	return utils.ResponseOK(ctx, "Berhasil mengambil riwayat pesanan.", userOrders)
}

// GetUserOrderByCode godoc
// @Summary Mengambil detail 1 pesanan pengguna
// @Description Mengambil detail spesifik pesanan berdasarkan kode pesanan untuk user yang login.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param orderCode path string true "Order Code"
// @Success 200 {object} models.APIResponse{data=models.OrderRecord} "Berhasil mengambil detail pesanan"
// @Failure 404 {object} models.APIResponse "Pesanan tidak ditemukan"
// @Router /user/orders/{orderCode} [get]
func GetUserOrderByCode(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)
	requestedOrderCode := ctx.Params("orderCode")

	if requestedOrderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi.")
	}

	var orderRecord models.OrderRecord
	var paidAt, expiredAt sql.NullTime
	err := database.DB.QueryRow(`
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
		WHERE LOWER(o.order_code) = LOWER($1) AND (o.user_id = $2 OR LOWER(o.user_email) = LOWER($3))
	`, requestedOrderCode, authenticatedUserID, authenticatedUserEmail).Scan(
		&orderRecord.ID, &orderRecord.OrderCode, &orderRecord.UserID, &orderRecord.EventID, &orderRecord.EventStatus, &orderRecord.EventTitle, &orderRecord.Artist, &orderRecord.Venue, &orderRecord.Date,
		&orderRecord.OpenGate, &orderRecord.EventTime, &orderRecord.VenueAddress,
		&orderRecord.CategoryName, &orderRecord.Quantity, &orderRecord.TotalPrice, &orderRecord.PromoCode, &orderRecord.DiscountAmount, &orderRecord.UserName, &orderRecord.UserEmail, &orderRecord.QRCode, &orderRecord.SeatNumbers,
		&orderRecord.AttendeeNames, &orderRecord.CheckedInSeats, &orderRecord.Status,
		&orderRecord.PaymentMethod, &orderRecord.PaymentAccount, &orderRecord.PaymentAccountHolder,
		&orderRecord.SnapToken, &orderRecord.SnapRedirectURL, &orderRecord.MidtransTransactionID,
		&orderRecord.MidtransPaymentType, &orderRecord.PaymentStatus, &paidAt, &expiredAt,
		&orderRecord.CreatedAt,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan atau bukan milik akun Anda.")
		}
		return utils.ResponseInternalError(ctx, "Gagal mengambil detail pesanan.", err)
	}
	if paidAt.Valid {
		t := paidAt.Time
		orderRecord.PaidAt = &t
	}
	if expiredAt.Valid {
		t := expiredAt.Time
		orderRecord.PaymentExpiredAt = &t
	}

	models.BuildOrderTickets(&orderRecord)
	return utils.ResponseOK(ctx, "Berhasil mengambil detail pesanan.", orderRecord)
}

// UpdateUserProfile godoc
// @Summary Memperbarui profil pengguna
// @Description Mengubah nama lengkap dan nomor telepon pengguna terautentikasi.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param payload body models.UpdateProfileInput true "Update Profile Payload"
// @Success 200 {object} models.APIResponse{data=models.UserRecord} "Profil berhasil diperbarui"
// @Failure 400 {object} models.APIResponse "Nama wajib diisi"
// @Router /user/profile [put]
func UpdateUserProfile(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	if authenticatedUserID == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi tidak valid.")
	}

	var updateProfileReq models.UpdateProfileInput
	if err := ctx.BodyParser(&updateProfileReq); err != nil {
		return utils.ResponseBadRequest(ctx, "Format payload request tidak valid.")
	}

	updateProfileReq.Name = strings.TrimSpace(updateProfileReq.Name)
	updateProfileReq.Phone = strings.TrimSpace(updateProfileReq.Phone)

	if updateProfileReq.Name == "" {
		return utils.ResponseBadRequest(ctx, "Nama lengkap tidak boleh kosong.")
	}

	setClauses := []string{"name = $1", "phone = $2", "updated_at = NOW()"}
	args := []interface{}{updateProfileReq.Name, updateProfileReq.Phone}
	argIdx := 3

	if updateProfileReq.DefaultRefundBank != nil {
		setClauses = append(setClauses, fmt.Sprintf("default_refund_bank = $%d", argIdx))
		args = append(args, strings.TrimSpace(*updateProfileReq.DefaultRefundBank))
		argIdx++
	}
	if updateProfileReq.DefaultRefundAccount != nil {
		setClauses = append(setClauses, fmt.Sprintf("default_refund_account = $%d", argIdx))
		args = append(args, strings.TrimSpace(*updateProfileReq.DefaultRefundAccount))
		argIdx++
	}
	if updateProfileReq.DefaultRefundHolder != nil {
		setClauses = append(setClauses, fmt.Sprintf("default_refund_holder = $%d", argIdx))
		args = append(args, strings.TrimSpace(*updateProfileReq.DefaultRefundHolder))
		argIdx++
	}
	if updateProfileReq.EmailPromoOptOut != nil {
		setClauses = append(setClauses, fmt.Sprintf("email_promo_opt_out = $%d", argIdx))
		args = append(args, *updateProfileReq.EmailPromoOptOut)
		argIdx++
	}

	args = append(args, authenticatedUserID)
	updateQuery := fmt.Sprintf("UPDATE users SET %s WHERE id = $%d", strings.Join(setClauses, ", "), argIdx)
	updateResult, err := database.DB.Exec(updateQuery, args...)

	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal memperbarui profil pengguna.", err)
	}

	affectedRows, _ := updateResult.RowsAffected()
	if affectedRows == 0 {
		return utils.ResponseNotFound(ctx, "Pengguna tidak ditemukan.")
	}

	var updatedUserProfile models.UserRecord
	_ = database.DB.QueryRow(`
		SELECT id, email, name, phone, role, is_verified,
		       COALESCE(email_promo_opt_out, FALSE),
		       COALESCE(default_refund_bank, ''), COALESCE(default_refund_account, ''), COALESCE(default_refund_holder, ''),
		       created_at, updated_at
		FROM users WHERE id = $1
	`, authenticatedUserID).Scan(
		&updatedUserProfile.ID, &updatedUserProfile.Email, &updatedUserProfile.Name, &updatedUserProfile.Phone,
		&updatedUserProfile.Role, &updatedUserProfile.IsVerified,
		&updatedUserProfile.EmailPromoOptOut,
		&updatedUserProfile.DefaultRefundBank, &updatedUserProfile.DefaultRefundAccount, &updatedUserProfile.DefaultRefundHolder,
		&updatedUserProfile.CreatedAt, &updatedUserProfile.UpdatedAt,
	)

	return utils.ResponseOK(ctx, "Profil berhasil diperbarui.", updatedUserProfile)
}

// ChangeUserPassword godoc
// @Summary Mengubah kata sandi akun
// @Description Mengubah kata sandi user dengan mengonfirmasi kata sandi lama.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param payload body models.ChangePasswordInput true "Change Password Payload"
// @Success 200 {object} models.APIResponse "Kata sandi akun Anda berhasil diperbarui"
// @Failure 400 {object} models.APIResponse "Kata sandi lama salah / minimal 6 karakter"
// @Router /user/change-password [post]
func ChangeUserPassword(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	if authenticatedUserID == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi tidak valid.")
	}

	var changePasswordReq models.ChangePasswordInput
	if err := ctx.BodyParser(&changePasswordReq); err != nil {
		return utils.ResponseBadRequest(ctx, "Format payload request tidak valid.")
	}

	if changePasswordReq.OldPassword == "" || changePasswordReq.NewPassword == "" {
		return utils.ResponseBadRequest(ctx, "Kata sandi lama dan baru wajib diisi.")
	}

	if len(changePasswordReq.NewPassword) < 6 {
		return utils.ResponseBadRequest(ctx, "Kata sandi baru minimal 6 karakter.")
	}

	var currentPasswordHash string
	err := database.DB.QueryRow("SELECT password_hash FROM users WHERE id = $1", authenticatedUserID).Scan(&currentPasswordHash)
	if err != nil {
		return utils.ResponseNotFound(ctx, "Data akun tidak ditemukan.")
	}

	if !utils.CheckPasswordHash(changePasswordReq.OldPassword, currentPasswordHash) {
		return utils.ResponseBadRequest(ctx, "Kata sandi lama Anda tidak sesuai.")
	}

	newPasswordHash, err := utils.HashPassword(changePasswordReq.NewPassword)
	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal mengamankan kata sandi baru.", err)
	}

	_, err = database.DB.Exec("UPDATE users SET password_hash = $1, updated_at = NOW() WHERE id = $2", newPasswordHash, authenticatedUserID)
	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal memperbarui kata sandi.", err)
	}

	return utils.ResponseOK(ctx, "Kata sandi akun Anda berhasil diperbarui.", nil)
}

// GetUserDashboardSummary godoc
// @Summary Mengambil ringkasan statistik dashboard user
// @Description Mengambil statistik total tiket dibeli, konser mendatang, konser selesai, dan refund aktif.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Success 200 {object} models.APIResponse{data=models.UserDashboardSummary} "Berhasil mengambil ringkasan statistik akun"
// @Router /user/dashboard-summary [get]
func GetUserDashboardSummary(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)

	var dashboardSummary models.UserDashboardSummary

	err := database.DB.QueryRow(`
		SELECT
			COALESCE((SELECT SUM(o.quantity) FROM orders o WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2)) AND UPPER(o.status) NOT IN ('REFUNDED', 'CANCELLED')), 0),
			COALESCE((SELECT COUNT(*) FROM orders o JOIN events e ON e.id = o.event_id WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2)) AND UPPER(o.status) IN ('ISSUED', 'VERIFIED', 'REMINDED') AND e.event_date_time > NOW()), 0),
			COALESCE((SELECT COUNT(*) FROM orders o JOIN events e ON e.id = o.event_id WHERE (o.user_id = $1 OR LOWER(o.user_email) = LOWER($2)) AND UPPER(o.status) IN ('ISSUED', 'VERIFIED', 'REMINDED', 'CHECKED_IN') AND e.event_date_time <= NOW()), 0),
			COALESCE((SELECT COUNT(*) FROM refund_requests WHERE LOWER(user_email) = LOWER($2) AND UPPER(status) = 'PENDING'), 0)
	`, authenticatedUserID, authenticatedUserEmail).Scan(
		&dashboardSummary.TotalTicketsBought,
		&dashboardSummary.UpcomingEventsCount,
		&dashboardSummary.PastEventsCount,
		&dashboardSummary.ActiveRefundsCount,
	)
	if err != nil && err != sql.ErrNoRows {
		return utils.ResponseInternalError(ctx, "Gagal mengambil ringkasan statistik akun.", err)
	}

	return utils.ResponseOK(ctx, "Berhasil mengambil ringkasan statistik akun.", dashboardSummary)
}

// GetUserRefunds godoc
// @Summary Mengambil daftar pengajuan refund pengguna
// @Description Mengambil riwayat pengajuan refund tiket beserta status persetujuan dari admin.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Success 200 {object} models.APIResponse{data=[]models.RefundRequestRecord} "Berhasil mengambil data pengajuan refund"
// @Router /user/refunds [get]
func GetUserRefunds(ctx *fiber.Ctx) error {
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)
	if authenticatedUserEmail == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi tidak valid.")
	}

	refundRows, err := database.DB.Query(`
		SELECT r.id, r.order_id, r.order_code, r.user_email, r.bank_name, r.account_number, 
		       r.account_holder, COALESCE(r.reason, ''), r.refund_amount, r.status, 
		       COALESCE(r.admin_note, ''), r.created_at, r.updated_at,
		       COALESCE(o.event_title, ''), COALESCE(o.category_name, ''), 
		       COALESCE(o.quantity, 0), COALESCE(o.user_name, '')
		FROM refund_requests r
		LEFT JOIN orders o ON r.order_id = o.id
		WHERE LOWER(r.user_email) = LOWER($1) AND r.status != 'OTP_SENT'
		ORDER BY r.created_at DESC
	`, authenticatedUserEmail)

	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal mengambil data pengajuan refund.", err)
	}
	defer refundRows.Close()

	refundList := make([]models.RefundRequestRecord, 0)
	for refundRows.Next() {
		var refundRecord models.RefundRequestRecord
		rowScanErr := refundRows.Scan(
			&refundRecord.ID, &refundRecord.OrderID, &refundRecord.OrderCode, &refundRecord.UserEmail, &refundRecord.BankName, &refundRecord.AccountNumber,
			&refundRecord.AccountHolder, &refundRecord.Reason, &refundRecord.RefundAmount, &refundRecord.Status, &refundRecord.AdminNote,
			&refundRecord.CreatedAt, &refundRecord.UpdatedAt, &refundRecord.EventTitle, &refundRecord.CategoryName, &refundRecord.Quantity, &refundRecord.UserName,
		)
		if rowScanErr != nil {
			continue
		}
		refundList = append(refundList, refundRecord)
	}

	return utils.ResponseOK(ctx, "Berhasil mengambil data pengajuan refund.", refundList)
}
