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
	rawAuthHeader := ctx.Get("Authorization")
	if rawAuthHeader != "" && strings.HasPrefix(rawAuthHeader, "Bearer ") {
		rawBearerToken := strings.TrimPrefix(rawAuthHeader, "Bearer ")
		claims, err := utils.ValidateUserToken(rawBearerToken)
		if err == nil && claims != nil {
			authenticatedUserID = claims.UserID
			if createOrderReq.UserEmail == "" {
				createOrderReq.UserEmail = claims.Email
			}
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
