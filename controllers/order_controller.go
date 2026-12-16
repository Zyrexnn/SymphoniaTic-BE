package controllers

import (
	"errors"
	"fmt"
	"log"
	"net/mail"
	"strings"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/Zyrexnn/SymphoniaTic-be/services"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/gofiber/fiber/v2"
)

type OrderController struct {
	repo        repositories.OrderRepository
	midtransSvc services.MidtransService
}

func NewOrderController(repo repositories.OrderRepository) *OrderController {
	return &OrderController{repo: repo}
}

func NewOrderControllerWithMidtrans(repo repositories.OrderRepository, midtransSvc services.MidtransService) *OrderController {
	return &OrderController{
		repo:        repo,
		midtransSvc: midtransSvc,
	}
}

// CreateOrder godoc
// @Summary Membeli tiket / Membuat pesanan
// @Description Membuat pesanan tiket baru untuk event tertentu baik sebagai Guest maupun Logged-in User dengan metode pembayaran yang divalidasi (BCA_VA, MANDIRI_VA, BNI_VA, BRI_VA, GOPAY, OVO, DANA, QRIS).
// @Tags Public - Orders
// @Accept json
// @Produce json
// @Param payload body models.CreateOrderRequest true "Order Request Payload"
// @Success 201 {object} models.APIResponse{data=models.OrderRecord} "Pemesanan tiket berhasil!"
// @Failure 400 {object} models.APIResponse "Payload tidak valid / Quota habis"
// @Failure 500 {object} models.APIResponse "Gagal memproses pemesanan"
// @Router /orders [post]
func (c *OrderController) CreateOrder(ctx *fiber.Ctx) error {
	var createOrderReq models.CreateOrderRequest
	if err := ctx.BodyParser(&createOrderReq); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Format request tidak valid",
			Error:   err.Error(),
		})
	}

	var authenticatedUserID string
	rawAuthHeader := strings.TrimSpace(ctx.Get("Authorization"))
	if rawAuthHeader != "" {
		if !strings.HasPrefix(rawAuthHeader, "Bearer ") {
			return utils.ResponseUnauthorized(ctx, "Format token otorisasi tidak valid.")
		}
		rawBearerToken := strings.TrimSpace(strings.TrimPrefix(rawAuthHeader, "Bearer "))
		claims, err := utils.ValidateUserToken(rawBearerToken)
		if err != nil || claims == nil {
			return utils.ResponseUnauthorized(ctx, "Token sesi tidak valid atau telah kedaluwarsa.")
		}
		authenticatedUserID = claims.UserID
		if createOrderReq.UserEmail == "" {
			createOrderReq.UserEmail = claims.Email
		}
	}

	if (createOrderReq.UserName == "" && authenticatedUserID == "") || createOrderReq.UserEmail == "" || createOrderReq.TicketCategoryID == "" {
		return utils.ResponseBadRequest(ctx, "Nama, Email, dan Kategori Tiket wajib diisi")
	}

	createOrderReq.UserEmail = strings.TrimSpace(strings.ToLower(createOrderReq.UserEmail))
	if _, err := mail.ParseAddress(createOrderReq.UserEmail); err != nil || !strings.Contains(createOrderReq.UserEmail, ".") {
		return utils.ResponseBadRequest(ctx, "Format alamat email pemesan tidak valid")
	}

	if createOrderReq.Quantity < 1 || createOrderReq.Quantity > 4 {
		return utils.ResponseBadRequest(ctx, "Maksimal pemesanan adalah 1 hingga 4 tiket per transaksi")
	}

	if authenticatedUserID == "" && createOrderReq.Quantity > 2 {
		return utils.ResponseBadRequest(ctx, "Pembelian tanpa login dibatasi maksimal 2 tiket per transaksi. Silakan masuk untuk memesan hingga 4 tiket.")
	}

	createOrderReq.PromoCode = strings.ToUpper(strings.TrimSpace(createOrderReq.PromoCode))
	createOrderReq.PaymentMethod = strings.ToUpper(strings.TrimSpace(createOrderReq.PaymentMethod))
	createOrderReq.PaymentAccount = strings.TrimSpace(createOrderReq.PaymentAccount)
	createOrderReq.PaymentAccountHolder = strings.TrimSpace(createOrderReq.PaymentAccountHolder)

	if !models.IsValidPaymentMethod(createOrderReq.PaymentMethod) {
		return utils.ResponseBadRequest(ctx, "Metode pembayaran tidak valid. Pilih Virtual Account, E-Wallet, atau QRIS yang tersedia.")
	}

	if models.IsEWalletPaymentMethod(createOrderReq.PaymentMethod) {
		var digits strings.Builder
		for _, r := range createOrderReq.PaymentAccount {
			if r >= '0' && r <= '9' {
				digits.WriteRune(r)
			}
		}
		normalizedPhone := digits.String()
		if len(normalizedPhone) < 9 || len(normalizedPhone) > 15 {
			return utils.ResponseBadRequest(ctx, "Nomor HP E-Wallet wajib diisi (9 hingga 15 digit angka).")
		}
		createOrderReq.PaymentAccount = normalizedPhone
	}

	if createOrderReq.PaymentAccountHolder == "" {
		createOrderReq.PaymentAccountHolder = strings.TrimSpace(createOrderReq.UserName)
	}

	orderRecord, err := c.repo.CreateOrder(ctx.Context(), &createOrderReq, authenticatedUserID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Kategori tiket tidak ditemukan")
		}
		if errors.Is(err, repositories.ErrEventCancelled) {
			return utils.ResponseBadRequest(ctx, "Pembelian tiket ditolak karena acara konser ini telah dibatalkan oleh penyelenggara.")
		}
		if errors.Is(err, repositories.ErrEventClosed) {
			return utils.ResponseBadRequest(ctx, "Penjualan tiket untuk pertunjukan ini telah ditutup karena konser sudah dimulai.")
		}
		if errors.Is(err, repositories.ErrQuotaExceeded) ||
			errors.Is(err, repositories.ErrUserTicketLimitExceeded) ||
			errors.Is(err, repositories.ErrInvalidSeatSelection) ||
			errors.Is(err, repositories.ErrPromoInvalid) ||
			errors.Is(err, repositories.ErrPromoInactive) ||
			errors.Is(err, repositories.ErrPromoExpired) ||
			errors.Is(err, repositories.ErrPromoQuotaExceeded) ||
			errors.Is(err, repositories.ErrPromoMinOrderNotMet) ||
			errors.Is(err, repositories.ErrPromoAlreadyUsed) ||
			errors.Is(err, repositories.ErrPromoMemberOnly) {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		if errors.Is(err, repositories.ErrSeatUnavailable) {
			return ctx.Status(fiber.StatusConflict).JSON(models.APIResponse{
				Success: false,
				Message: err.Error(),
			})
		}
		return utils.ResponseInternalError(ctx, "Gagal membuat pesanan tiket", err)
	}

	if orderRecord.TotalPrice > 0 && c.midtransSvc != nil && c.midtransSvc.IsConfigured() {
		snapResult, snapErr := c.midtransSvc.CreateSnapTransaction(ctx.Context(), orderRecord)
		if snapErr != nil {
			log.Printf("[MIDTRANS-SNAP] Gagal membuat transaksi Snap untuk order=%s err=%v", orderRecord.OrderCode, snapErr)
			if failErr := c.repo.FailPendingOrder(ctx.Context(), orderRecord.ID); failErr != nil {
				log.Printf("[MIDTRANS-SNAP] Gagal menjalankan kompensasi inventori order=%s err=%v", orderRecord.OrderCode, failErr)
			}
			return ctx.Status(fiber.StatusBadGateway).JSON(models.APIResponse{
				Success: false,
				Message: "Gagal terhubung ke layanan pembayaran Midtrans. Kuota dan kursi telah dilepaskan, silakan coba kembali.",
			})
		}

		expiredAt := snapResult.ExpiredAt
		if saveErr := c.repo.SaveOrderSnapData(ctx.Context(), orderRecord.ID, snapResult.Token, snapResult.RedirectURL, &expiredAt); saveErr != nil {
			log.Printf("[MIDTRANS-SNAP] Gagal menyimpan token Snap order=%s err=%v", orderRecord.OrderCode, saveErr)
			_ = c.repo.FailPendingOrder(ctx.Context(), orderRecord.ID)
			return utils.ResponseInternalError(ctx, "Gagal menyimpan sesi pembayaran Midtrans", saveErr)
		}

		orderRecord.SnapToken = snapResult.Token
		orderRecord.SnapRedirectURL = snapResult.RedirectURL
		orderRecord.PaymentExpiredAt = &expiredAt

		return utils.ResponseCreated(ctx, "Pesanan berhasil dibuat. Silakan selesaikan pembayaran melalui Midtrans.", *orderRecord)
	}

	if strings.EqualFold(orderRecord.Status, "ISSUED") {
		services.SendETicketEmail(*orderRecord)
		return utils.ResponseCreated(ctx, "Pembayaran terverifikasi dan E-Ticket resmi telah terbit.", *orderRecord)
	}

	return utils.ResponseCreated(ctx, "Pesanan berhasil dibuat dan menunggu pembayaran.", *orderRecord)
}

// GetAllOrders godoc
// @Summary Mengambil semua pesanan tiket (Admin)
// @Description Mengambil riwayat seluruh pesanan dengan filter pencarian teks dan status.
// @Tags Admin - Orders Management
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param search query string false "Search query (order code, name, email, event)"
// @Param status query string false "Filter by order status"
// @Success 200 {object} models.APIResponse{data=[]models.OrderRecord} "Daftar pesanan berhasil diambil"
// @Router /admin/orders [get]
func (c *OrderController) GetAllOrders(ctx *fiber.Ctx) error {
	searchQuery := ctx.Query("search")
	statusFilter := ctx.Query("status")

	allOrders, err := c.repo.GetAllOrders(ctx.Context(), searchQuery, statusFilter)
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal mengambil daftar pesanan",
			Error:   err.Error(),
		})
	}

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: "Daftar pesanan berhasil diambil",
		Data:    allOrders,
	})
}

// UpdateOrderStatus godoc
// @Summary Memperbarui status pesanan tiket (Admin)
// @Description Memperbarui status pesanan tiket (misal: CHECKED_IN, REMINDED, REFUNDED) oleh admin atau petugas.
// @Tags Admin - Orders Management
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Order ID"
// @Param payload body models.UpdateOrderStatusRequest true "Update Order Status Payload"
// @Success 200 {object} models.APIResponse "Status pesanan berhasil diperbarui"
// @Failure 404 {object} models.APIResponse "Pesanan tidak ditemukan"
// @Router /admin/orders/{id}/status [patch]
func (c *OrderController) UpdateOrderStatus(ctx *fiber.Ctx) error {
	orderID := ctx.Params("id")
	var updateStatusReq models.UpdateOrderStatusRequest
	if err := ctx.BodyParser(&updateStatusReq); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Format request tidak valid",
			Error:   err.Error(),
		})
	}

	if updateStatusReq.Status == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Status pesanan wajib diisi",
		})
	}

	var preOrderCode string
	if strings.EqualFold(strings.TrimSpace(updateStatusReq.Status), "CANCELLED") && c.midtransSvc != nil && c.midtransSvc.IsConfigured() {
		if existingOrd, fetchErr := c.repo.GetOrderByID(ctx.Context(), orderID); fetchErr == nil && existingOrd != nil && strings.EqualFold(existingOrd.Status, "PENDING_PAYMENT") {
			preOrderCode = existingOrd.OrderCode
		}
	}

	err := c.repo.UpdateOrderStatus(ctx.Context(), orderID, updateStatusReq.Status)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
				Success: false,
				Message: "Pesanan tidak ditemukan",
			})
		}
		if errors.Is(err, repositories.ErrInvalidOrderStatusTransition) {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal memperbarui status pesanan",
			Error:   err.Error(),
		})
	}

	if preOrderCode != "" {
		if cancelErr := c.midtransSvc.CancelTransaction(ctx.Context(), preOrderCode); cancelErr != nil && !errors.Is(cancelErr, services.ErrMidtransTransactionNotFound) {
			log.Printf("[MIDTRANS-CANCEL] Peringatan cancel transaksi Midtrans order=%s: %v", preOrderCode, cancelErr)
		}
	}

	// Mengirimkan notifikasi email pengingat acara jika status diubah menjadi REMINDED atau REMINDER
	if strings.ToUpper(strings.TrimSpace(updateStatusReq.Status)) == "REMINDED" || strings.ToUpper(strings.TrimSpace(updateStatusReq.Status)) == "REMINDER" {
		ord, fetchErr := c.repo.GetOrderByID(ctx.Context(), orderID)
		if fetchErr == nil && ord != nil {
			services.SendEventReminderEmailWithSchedule(ord.UserEmail, ord.UserName, ord.EventTitle, ord.Venue, ord.VenueAddress, ord.Date, ord.EventTime, ord.OpenGate, ord.OrderCode)
		}
	}

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: fmt.Sprintf("Status pesanan berhasil diperbarui menjadi %s", updateStatusReq.Status),
	})
}

func (c *OrderController) CancelOrder(ctx *fiber.Ctx) error {
	orderCode := strings.TrimSpace(ctx.Params("orderCode"))
	if orderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi")
	}

	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)
	if authenticatedUserID == "" {
		rawAuthHeader := ctx.Get("Authorization")
		if rawAuthHeader != "" && strings.HasPrefix(rawAuthHeader, "Bearer ") {
			rawBearerToken := strings.TrimPrefix(rawAuthHeader, "Bearer ")
			if claims, err := utils.ValidateUserToken(rawBearerToken); err == nil && claims != nil {
				authenticatedUserID = claims.UserID
				authenticatedUserEmail = claims.Email
			}
		}
	}

	var guestEmail string
	if authenticatedUserID != "" {
		// Untuk user terautentikasi, selalu gunakan email dari klaim JWT agar input body tidak dapat menyamar sebagai pengguna lain
		guestEmail = strings.TrimSpace(strings.ToLower(authenticatedUserEmail))
	} else {
		var req models.CancelOrderRequest
		_ = ctx.BodyParser(&req)
		guestEmail = strings.TrimSpace(strings.ToLower(req.Email))
	}

	if authenticatedUserID == "" && guestEmail == "" {
		return utils.ResponseBadRequest(ctx, "Email pemesan atau sesi login diperlukan untuk membatalkan pesanan.")
	}

	cancelledOrder, err := c.repo.CancelPendingOrder(ctx.Context(), orderCode, authenticatedUserID, guestEmail)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan")
		}
		if errors.Is(err, repositories.ErrOrderNotOwned) {
			return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
				Success: false,
				Message: "Pesanan ini tidak cocok dengan akun atau email yang Anda masukkan.",
			})
		}
		if errors.Is(err, repositories.ErrOrderCannotBeCancelled) {
			return utils.ResponseBadRequest(ctx, "Pesanan tidak dapat dibatalkan karena statusnya sudah bukan menunggu pembayaran.")
		}
		return utils.ResponseInternalError(ctx, "Gagal membatalkan pesanan", err)
	}

	if c.midtransSvc != nil && c.midtransSvc.IsConfigured() {
		if cancelErr := c.midtransSvc.CancelTransaction(ctx.Context(), cancelledOrder.OrderCode); cancelErr != nil && !errors.Is(cancelErr, services.ErrMidtransTransactionNotFound) {
			log.Printf("[MIDTRANS-CANCEL] Peringatan cancel transaksi Midtrans order=%s: %v", cancelledOrder.OrderCode, cancelErr)
		}
	}

	return utils.ResponseOK(ctx, "Pesanan berhasil dibatalkan. Kuota tiket, kursi, dan promo telah dilepaskan kembali.", *cancelledOrder)
}

func (c *OrderController) ResendETicket(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)
	if authenticatedUserID == "" && authenticatedUserEmail == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi login tidak valid")
	}

	orderCode := strings.TrimSpace(ctx.Params("orderCode"))
	if orderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi")
	}

	orderRecord, err := c.repo.GetUserOrderByCode(ctx.Context(), orderCode, authenticatedUserID, authenticatedUserEmail)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan atau bukan milik akun Anda")
		}
		return utils.ResponseInternalError(ctx, "Gagal mengambil data pesanan", err)
	}

	normStatus := strings.ToUpper(strings.TrimSpace(orderRecord.Status))
	if normStatus != "ISSUED" && normStatus != "VERIFIED" && normStatus != "REMINDED" {
		return utils.ResponseBadRequest(ctx, "E-Ticket hanya dapat dikirim ulang untuk tiket yang sudah lunas dan aktif.")
	}

	services.SendETicketEmail(*orderRecord)
	return utils.ResponseOK(ctx, fmt.Sprintf("E-Ticket berhasil dikirim ulang ke alamat email %s.", orderRecord.UserEmail), nil)
}

func (c *OrderController) UpdateAttendeeNames(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	if authenticatedUserID == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi login tidak valid")
	}

	orderCode := strings.TrimSpace(ctx.Params("orderCode"))
	if orderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi")
	}

	var req models.UpdateAttendeeNamesRequest
	if err := ctx.BodyParser(&req); err != nil {
		return utils.ResponseBadRequest(ctx, "Format data nama pemegang tiket tidak valid")
	}

	cleaned := make([]string, 0, len(req.AttendeeNames))
	for _, n := range req.AttendeeNames {
		trimmed := strings.TrimSpace(n)
		if trimmed == "" {
			return utils.ResponseBadRequest(ctx, "Semua nama pemegang tiket wajib diisi")
		}
		cleaned = append(cleaned, trimmed)
	}
	if len(cleaned) == 0 {
		return utils.ResponseBadRequest(ctx, "Minimal satu nama pemegang tiket wajib diisi")
	}

	existingOrder, err := c.repo.GetOrderByCode(ctx.Context(), orderCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan")
		}
		return utils.ResponseInternalError(ctx, "Gagal memeriksa pesanan", err)
	}
	if existingOrder.Quantity > 0 && len(cleaned) != existingOrder.Quantity {
		return utils.ResponseBadRequest(ctx, fmt.Sprintf("Jumlah nama pemegang tiket harus sesuai dengan jumlah tiket (%d).", existingOrder.Quantity))
	}

	updated, err := c.repo.UpdateAttendeeNames(ctx.Context(), orderCode, authenticatedUserID, strings.Join(cleaned, ", "))
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan")
		}
		if errors.Is(err, repositories.ErrOrderNotOwned) {
			return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
				Success: false,
				Message: "Anda tidak memiliki izin mengubah pesanan ini",
			})
		}
		if errors.Is(err, repositories.ErrInvalidOrderStatusTransition) {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		return utils.ResponseInternalError(ctx, "Gagal memperbarui nama pemegang tiket", err)
	}

	return utils.ResponseOK(ctx, "Nama pemegang tiket berhasil diperbarui.", *updated)
}
