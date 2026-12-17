package controllers

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/config"
	"github.com/Zyrexnn/SymphoniaTic-be/database"
	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/Zyrexnn/SymphoniaTic-be/services"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/gofiber/fiber/v2"
)

type RefundController struct {
	repo      repositories.RefundRepository
	orderRepo repositories.OrderRepository
}

func NewRefundController(repo repositories.RefundRepository) *RefundController {
	var orderRepo repositories.OrderRepository
	if database.DB != nil {
		orderRepo = repositories.NewOrderRepository(database.DB)
	}
	return &RefundController{
		repo:      repo,
		orderRepo: orderRepo,
	}
}

func NewRefundControllerWithOrderRepo(repo repositories.RefundRepository, orderRepo repositories.OrderRepository) *RefundController {
	return &RefundController{
		repo:      repo,
		orderRepo: orderRepo,
	}
}

func validateOrderRefundEligibility(targetOrder *models.OrderRecord) (int, string) {
	normalizedOrderStatus := strings.ToUpper(strings.TrimSpace(targetOrder.Status))
	if normalizedOrderStatus == "CHECKED_IN" || strings.TrimSpace(targetOrder.CheckedInSeats) != "" {
		return fiber.StatusBadRequest, "Tiket sudah di-scan (Check In) pada venue dan tidak dapat dikembalikan / refund"
	}
	if normalizedOrderStatus == "REFUND_REQUESTED" || normalizedOrderStatus == "REFUNDED" {
		return fiber.StatusBadRequest, "Pengajuan refund untuk tiket ini sedang diproses atau sudah selesai"
	}
	if normalizedOrderStatus == "CANCELLED" {
		return fiber.StatusBadRequest, "Pesanan ini sudah dibatalkan sebelumnya"
	}
	if normalizedOrderStatus != "ISSUED" && normalizedOrderStatus != "VERIFIED" && normalizedOrderStatus != "REMINDED" {
		return fiber.StatusBadRequest, "Status tiket tidak memenuhi syarat untuk pengajuan refund"
	}

	isEventDisrupted := strings.EqualFold(strings.TrimSpace(targetOrder.EventStatus), "CANCELLED") ||
		strings.EqualFold(strings.TrimSpace(targetOrder.EventStatus), "RESCHEDULED")

	if !isEventDisrupted {
		if concertDt, err := utils.ParseConcertDateTime(targetOrder.Date, targetOrder.EventTime); err == nil && !concertDt.IsZero() {
			now := time.Now()
			if now.After(concertDt) {
				return fiber.StatusBadRequest, "Pengajuan refund tidak dapat dilakukan karena acara konser telah dimulai atau selesai"
			}
			cutoff := config.RefundCutoffDuration()
			if time.Until(concertDt) < cutoff {
				return fiber.StatusBadRequest, fmt.Sprintf("Pengajuan refund ditutup maksimal %d jam sebelum jadwal konser dimulai", int(cutoff.Hours()))
			}
		}
	}

	return 0, ""
}

// RequestRefundOTP godoc
// @Summary Meminta kode OTP untuk pengajuan refund
// @Description Meminta kode OTP yang akan dikirimkan ke email pemilik tiket untuk validasi refund sekaligus mengembalikan metadata metode pembayaran awal (paymentMethod, paymentAccount, canAutoFillFromPayment) untuk auto-fill tujuan refund.
// @Tags Refunds
// @Accept json
// @Produce json
// @Param payload body models.RequestRefundOTPInput true "Request Refund OTP Payload"
// @Success 200 {object} models.APIResponse "Kode OTP verifikasi refund telah dikirim"
// @Failure 400 {object} models.APIResponse "Data request tidak valid / Tiket tidak memenuhi syarat refund"
// @Failure 404 {object} models.APIResponse "Kode pesanan tidak ditemukan"
// @Router /refunds/request-otp [post]
func (c *RefundController) RequestRefundOTP(ctx *fiber.Ctx) error {
	var requestOTPInput models.RequestRefundOTPInput
	if err := ctx.BodyParser(&requestOTPInput); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Format data request tidak valid",
			Error:   err.Error(),
		})
	}

	orderCode := strings.TrimSpace(requestOTPInput.OrderCode)
	userEmail := strings.ToLower(strings.TrimSpace(requestOTPInput.UserEmail))

	if orderCode == "" || userEmail == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Kode pesanan dan email wajib diisi",
		})
	}

	if c.orderRepo == nil && database.DB != nil {
		c.orderRepo = repositories.NewOrderRepository(database.DB)
	}
	if c.orderRepo == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Layanan verifikasi pesanan tidak tersedia",
		})
	}

	targetOrder, err := c.orderRepo.GetOrderByCode(ctx.Context(), orderCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
				Success: false,
				Message: "Kode pesanan tidak ditemukan",
			})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal memverifikasi pesanan",
			Error:   err.Error(),
		})
	}

	if !strings.EqualFold(targetOrder.UserEmail, userEmail) {
		return ctx.Status(fiber.StatusUnauthorized).JSON(models.APIResponse{
			Success: false,
			Message: "Email tidak cocok dengan pemegang tiket ini",
		})
	}

	if errStatus, errMsg := validateOrderRefundEligibility(targetOrder); errStatus != 0 {
		return ctx.Status(errStatus).JSON(models.APIResponse{
			Success: false,
			Message: errMsg,
		})
	}

	otpCode, err := utils.GenerateCryptoOTP()
	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal membuat kode verifikasi OTP", err)
	}
	expiresAt := time.Now().Add(config.RefundOTPTTL())

	err = c.repo.RequestRefundOTP(ctx.Context(), targetOrder.OrderCode, targetOrder.UserEmail, otpCode, expiresAt, targetOrder.TotalPrice, targetOrder.ID)
	if err != nil {
		if errors.Is(err, repositories.ErrOTPCooldown) {
			return ctx.Status(fiber.StatusTooManyRequests).JSON(models.APIResponse{
				Success: false,
				Message: "Mohon tunggu 60 detik sebelum meminta kode OTP refund baru",
			})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal membuat kode verifikasi OTP",
			Error:   err.Error(),
		})
	}

	services.SendRefundOTPEmail(targetOrder.UserEmail, targetOrder.OrderCode, otpCode)

	isOriginalEWallet := models.IsEWalletPaymentMethod(targetOrder.PaymentMethod)
	hasStoredAccount := strings.TrimSpace(targetOrder.PaymentAccount) != ""
	canAutoFill := isOriginalEWallet && hasStoredAccount
	defaultBankName := models.DefaultBankNameFromPaymentMethod(targetOrder.PaymentMethod)
	accountHolder := strings.TrimSpace(targetOrder.PaymentAccountHolder)
	if accountHolder == "" {
		accountHolder = strings.TrimSpace(targetOrder.UserName)
	}

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: "Kode OTP verifikasi refund telah dikirim ke email " + targetOrder.UserEmail,
		Data: fiber.Map{
			"orderCode":               targetOrder.OrderCode,
			"userEmail":               targetOrder.UserEmail,
			"expiresIn":               "10 Menit",
			"paymentMethod":           targetOrder.PaymentMethod,
			"paymentMethodLabel":      models.FormatPaymentMethodLabel(targetOrder.PaymentMethod),
			"paymentAccount":          targetOrder.PaymentAccount,
			"paymentAccountHolder":    accountHolder,
			"defaultBankName":         defaultBankName,
			"canAutoFillFromPayment":  canAutoFill,
			"originalMethodIsEWallet": isOriginalEWallet,
			"needsAccountNumber":      isOriginalEWallet && !hasStoredAccount,
		},
	})
}

func resolveRefundDestination(order *models.OrderRecord, bankName, accountNumber, accountHolder string, useOriginal bool) (bank, account, holder, errMsg string) {
	if useOriginal {
		if !models.IsEWalletPaymentMethod(order.PaymentMethod) {
			return "", "", "", "Metode pembayaran awal tidak mendukung pengembalian otomatis. Silakan isi tujuan pengembalian dana secara manual."
		}
		// Nama tujuan dikunci di sisi server berdasarkan metode pembayaran order agar klien tidak bisa memanipulasinya.
		bank = models.FormatPaymentMethodLabel(order.PaymentMethod)
		rawAccount := strings.TrimSpace(accountNumber)
		if rawAccount == "" {
			rawAccount = strings.TrimSpace(order.PaymentAccount)
		}
		if rawAccount == "" {
			return "", "", "", fmt.Sprintf("Nomor %s wajib diisi untuk pengembalian ke metode pembayaran awal.", bank)
		}
		cleanAcc, err := models.NormalizeRefundAccountNumber(rawAccount, true)
		if err != nil {
			return "", "", "", err.Error()
		}
		holder = strings.TrimSpace(accountHolder)
		if holder == "" {
			holder = strings.TrimSpace(order.PaymentAccountHolder)
		}
		if holder == "" {
			holder = strings.TrimSpace(order.UserName)
		}
		if holder == "" {
			return "", "", "", "Nama pemilik rekening wajib diisi"
		}
		return bank, cleanAcc, holder, ""
	}

	bank = strings.TrimSpace(bankName)
	rawAccount := strings.TrimSpace(accountNumber)
	holder = strings.TrimSpace(accountHolder)
	if bank == "" || rawAccount == "" || holder == "" {
		return "", "", "", "Nama bank, nomor rekening, dan nama pemilik rekening wajib diisi"
	}
	cleanAcc, err := models.NormalizeRefundAccountNumber(rawAccount, false)
	if err != nil {
		return "", "", "", err.Error()
	}
	return bank, cleanAcc, holder, ""
}

// SubmitRefund godoc
// @Summary Mengajukan formulir permohonan pengembalian dana (refund)
// @Description Mengirimkan detail rekening bank atau e-wallet dan alasan refund setelah memverifikasi kode OTP. Mendukung useOriginalPaymentMethod=true untuk order e-wallet dengan mengunci nama tujuan dari data pembayaran order.
// @Tags Refunds
// @Accept json
// @Produce json
// @Param payload body models.SubmitRefundInput true "Submit Refund Payload"
// @Success 200 {object} models.APIResponse "Permohonan pengembalian dana berhasil diajukan"
// @Failure 400 {object} models.APIResponse "Data tidak lengkap atau OTP tidak valid"
// @Failure 404 {object} models.APIResponse "Pengajuan refund tidak ditemukan"
// @Router /refunds/submit [post]
func (c *RefundController) SubmitRefund(ctx *fiber.Ctx) error {
	var submitRefundInput models.SubmitRefundInput
	if err := ctx.BodyParser(&submitRefundInput); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Format data request tidak valid",
			Error:   err.Error(),
		})
	}

	submitRefundInput.OrderCode = strings.TrimSpace(submitRefundInput.OrderCode)
	submitRefundInput.UserEmail = strings.ToLower(strings.TrimSpace(submitRefundInput.UserEmail))
	submitRefundInput.OTPCode = strings.TrimSpace(submitRefundInput.OTPCode)
	submitRefundInput.BankName = strings.TrimSpace(submitRefundInput.BankName)
	submitRefundInput.AccountNumber = strings.TrimSpace(submitRefundInput.AccountNumber)
	submitRefundInput.AccountHolder = strings.TrimSpace(submitRefundInput.AccountHolder)
	submitRefundInput.Reason = strings.TrimSpace(submitRefundInput.Reason)

	if submitRefundInput.OrderCode == "" || submitRefundInput.UserEmail == "" || submitRefundInput.OTPCode == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Kode pesanan, email, dan kode OTP wajib diisi",
		})
	}

	if c.orderRepo == nil && database.DB != nil {
		c.orderRepo = repositories.NewOrderRepository(database.DB)
	}
	if c.orderRepo == nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Layanan verifikasi pesanan tidak tersedia",
		})
	}
	targetOrder, err := c.orderRepo.GetOrderByCode(ctx.Context(), submitRefundInput.OrderCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
				Success: false,
				Message: "Kode pesanan tidak ditemukan",
			})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal memeriksa data pembayaran pesanan",
			Error:   err.Error(),
		})
	}
	if targetOrder == nil {
		return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
			Success: false,
			Message: "Kode pesanan tidak ditemukan",
		})
	}
	if !strings.EqualFold(targetOrder.UserEmail, submitRefundInput.UserEmail) {
		return ctx.Status(fiber.StatusUnauthorized).JSON(models.APIResponse{
			Success: false,
			Message: "Email tidak cocok dengan pemegang tiket ini",
		})
	}
	if errStatus, errMsg := validateOrderRefundEligibility(targetOrder); errStatus != 0 {
		return ctx.Status(errStatus).JSON(models.APIResponse{
			Success: false,
			Message: errMsg,
		})
	}

	destBank, destAccount, destHolder, destErr := resolveRefundDestination(
		targetOrder,
		submitRefundInput.BankName,
		submitRefundInput.AccountNumber,
		submitRefundInput.AccountHolder,
		submitRefundInput.UseOriginalPaymentMethod,
	)
	if destErr != "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: destErr,
		})
	}
	submitRefundInput.BankName = destBank
	submitRefundInput.AccountNumber = destAccount
	submitRefundInput.AccountHolder = destHolder

	refundRecord, err := c.repo.SubmitRefund(ctx.Context(), &submitRefundInput)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
				Success: false,
				Message: "Pengajuan refund untuk kode pesanan ini tidak ditemukan",
			})
		}
		if errors.Is(err, repositories.ErrUnauthorized) {
			return ctx.Status(fiber.StatusUnauthorized).JSON(models.APIResponse{
				Success: false,
				Message: "Email tidak cocok dengan permohonan refund",
			})
		}
		if errors.Is(err, repositories.ErrTicketInvalid) {
			return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
				Success: false,
				Message: "Status tiket tidak memenuhi syarat untuk pengajuan refund",
			})
		}
		if errors.Is(err, repositories.ErrOTPMaxExceed) {
			return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
				Success: false,
				Message: "Batas percobaan verifikasi OTP telah terlampaui. Silakan minta kode OTP baru",
			})
		}
		var errWrongCode *repositories.ErrOTPWrongCode
		if errors.As(err, &errWrongCode) {
			return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
				Success: false,
				Message: fmt.Sprintf("Kode OTP salah. Sisa percobaan: %d", errWrongCode.RemainingAttempts),
			})
		}
		if errors.Is(err, repositories.ErrOTPInvalid) {
			return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
				Success: false,
				Message: "Kode OTP salah atau sudah kedaluwarsa",
			})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal mengajukan permohonan refund",
			Error:   err.Error(),
		})
	}

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: "Pengajuan refund berhasil dikirim. Tim Finance akan meninjau dan memproses pengembalian dana Anda.",
		Data: fiber.Map{
			"id":            refundRecord.ID,
			"orderCode":     refundRecord.OrderCode,
			"status":        "PENDING",
			"bankName":      submitRefundInput.BankName,
			"accountNumber": submitRefundInput.AccountNumber,
			"accountHolder": submitRefundInput.AccountHolder,
			"refundAmount":  refundRecord.RefundAmount,
		},
	})
}

// GetRefundStatus godoc
// @Summary Memeriksa status pengajuan refund tiket
// @Description Mengecek status terkini (PENDING, APPROVED, REJECTED, COMPLETED) dari pengajuan refund.
// @Tags Refunds
// @Accept json
// @Produce json
// @Param payload body models.CheckRefundStatusRequest true "Check Refund Status Payload"
// @Success 200 {object} models.APIResponse "Berhasil mengambil status refund"
// @Failure 404 {object} models.APIResponse "Data pengajuan refund tidak ditemukan"
// @Router /refunds/status [post]
func (c *RefundController) GetRefundStatus(ctx *fiber.Ctx) error {
	var checkStatusInput models.CheckRefundStatusRequest
	if err := ctx.BodyParser(&checkStatusInput); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Format request tidak valid",
		})
	}

	orderCode := strings.TrimSpace(checkStatusInput.OrderCode)
	userEmail := strings.ToLower(strings.TrimSpace(checkStatusInput.UserEmail))

	if orderCode == "" || userEmail == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Kode pesanan dan email wajib diisi",
		})
	}

	refundRecord, orderStatus, err := c.repo.GetRefundStatus(ctx.Context(), orderCode, userEmail)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
				Success: false,
				Message: "Data pengajuan refund tidak ditemukan untuk kode dan email ini",
			})
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal mengambil status refund",
			Error:   err.Error(),
		})
	}

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: "Berhasil mengambil status refund",
		Data: fiber.Map{
			"orderStatus":  orderStatus,
			"refundDetail": refundRecord,
		},
	})
}

// AdminGetAllRefunds godoc
// @Summary Mengambil semua permohonan refund (Admin)
// @Description Mengambil seluruh permohonan refund tiket yang diajukan oleh pengguna.
// @Tags Admin - Refund Management
// @Security BearerAuth
// @Accept json
// @Produce json
// @Success 200 {object} models.APIResponse{data=[]models.RefundRequestRecord} "Berhasil mengambil daftar permohonan refund"
// @Router /admin/refunds [get]
func (c *RefundController) AdminGetAllRefunds(ctx *fiber.Ctx) error {
	refundList, err := c.repo.GetAllRefunds(ctx.Context())
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal mengambil daftar permohonan refund",
			Error:   err.Error(),
		})
	}

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: "Berhasil mengambil daftar permohonan refund",
		Data:    refundList,
	})
}

// AdminUpdateRefundStatus godoc
// @Summary Menyetujui atau menolak permohonan refund (Admin)
// @Description Memperbarui status permohonan refund menjadi APPROVED, REJECTED, atau COMPLETED beserta catatan admin.
// @Tags Admin - Refund Management
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path string true "Refund ID"
// @Param payload body models.UpdateRefundStatusRequest true "Update Refund Status Payload"
// @Success 200 {object} models.APIResponse "Status pengajuan refund berhasil diubah"
// @Failure 400 {object} models.APIResponse "Status tidak valid"
// @Failure 404 {object} models.APIResponse "Data refund tidak ditemukan"
// @Router /admin/refunds/{id}/status [patch]
func (c *RefundController) AdminUpdateRefundStatus(ctx *fiber.Ctx) error {
	refundID := ctx.Params("id")
	var updateRefundStatusReq models.UpdateRefundStatusRequest
	if err := ctx.BodyParser(&updateRefundStatusReq); err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Format data request tidak valid",
		})
	}

	newStatus := strings.ToUpper(strings.TrimSpace(updateRefundStatusReq.Status))
	if newStatus != "APPROVED" && newStatus != "REJECTED" && newStatus != "COMPLETED" {
		return ctx.Status(fiber.StatusBadRequest).JSON(models.APIResponse{
			Success: false,
			Message: "Status harus APPROVED, REJECTED, atau COMPLETED",
		})
	}

	updated, err := c.repo.UpdateRefundStatus(ctx.Context(), refundID, newStatus, updateRefundStatusReq.AdminNote)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return ctx.Status(fiber.StatusNotFound).JSON(models.APIResponse{
				Success: false,
				Message: "Data refund tidak ditemukan",
			})
		}
		if errors.Is(err, repositories.ErrInvalidOrderStatusTransition) {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		return ctx.Status(fiber.StatusInternalServerError).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal memperbarui status refund",
			Error:   err.Error(),
		})
	}

	services.SendRefundStatusNotificationEmail(updated.UserEmail, updated.OrderCode, updated.Status, updateRefundStatusReq.AdminNote, updated.RefundAmount)

	return ctx.JSON(models.APIResponse{
		Success: true,
		Message: fmt.Sprintf("Status pengajuan refund berhasil diubah menjadi %s", newStatus),
	})
}

// SubmitUserRefund godoc
// @Summary Pengajuan refund langsung 1-klik oleh anggota terautentikasi
// @Description Memungkinkan pengguna yang telah login mengajukan refund langsung dari dashboard tanpa verifikasi OTP email tambahan. Mendukung useOriginalPaymentMethod=true untuk order e-wallet (mengunci nama tujuan dari data pembayaran order) serta saveAsDefault untuk menyimpan rekening tujuan ke profil.
// @Tags User Profile
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param orderCode path string true "Order Code"
// @Param payload body models.SubmitUserRefundInput true "Submit User Refund Payload"
// @Success 201 {object} models.APIResponse{data=models.RefundRequestRecord} "Pengajuan refund berhasil dikirim"
// @Failure 400 {object} models.APIResponse "Data tidak lengkap atau tiket tidak memenuhi syarat refund"
// @Failure 403 {object} models.APIResponse "Pesanan bukan milik akun Anda"
// @Failure 404 {object} models.APIResponse "Kode pesanan tidak ditemukan"
// @Router /user/orders/{orderCode}/refund [post]
func (c *RefundController) SubmitUserRefund(ctx *fiber.Ctx) error {
	authenticatedUserID, _ := ctx.Locals("user_id").(string)
	authenticatedUserEmail, _ := ctx.Locals("user_email").(string)
	if authenticatedUserID == "" && authenticatedUserEmail == "" {
		return utils.ResponseUnauthorized(ctx, "Sesi login tidak valid")
	}

	orderCode := strings.TrimSpace(ctx.Params("orderCode"))
	if orderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi")
	}

	var input models.SubmitUserRefundInput
	if err := ctx.BodyParser(&input); err != nil {
		return utils.ResponseBadRequest(ctx, "Format data request tidak valid")
	}

	input.BankName = strings.TrimSpace(input.BankName)
	input.AccountNumber = strings.TrimSpace(input.AccountNumber)
	input.AccountHolder = strings.TrimSpace(input.AccountHolder)
	input.Reason = strings.TrimSpace(input.Reason)

	if !input.UseOriginalPaymentMethod && (input.BankName == "" || input.AccountNumber == "" || input.AccountHolder == "") {
		return utils.ResponseBadRequest(ctx, "Nama bank, nomor rekening, dan nama pemilik rekening wajib diisi")
	}

	if c.orderRepo == nil && database.DB != nil {
		c.orderRepo = repositories.NewOrderRepository(database.DB)
	}
	if c.orderRepo == nil {
		return utils.ResponseInternalError(ctx, "Layanan verifikasi pesanan tidak tersedia", nil)
	}

	targetOrder, err := c.orderRepo.GetOrderByCode(ctx.Context(), orderCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Kode pesanan tidak ditemukan")
		}
		return utils.ResponseInternalError(ctx, "Gagal memeriksa data pesanan", err)
	}
	if targetOrder == nil {
		return utils.ResponseNotFound(ctx, "Kode pesanan tidak ditemukan")
	}

	isOwner := (authenticatedUserID != "" && targetOrder.UserID == authenticatedUserID) ||
		(authenticatedUserEmail != "" && strings.EqualFold(targetOrder.UserEmail, authenticatedUserEmail))
	if !isOwner {
		return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
			Success: false,
			Message: "Anda tidak memiliki izin untuk mengajukan refund atas pesanan ini",
		})
	}

	if errStatus, errMsg := validateOrderRefundEligibility(targetOrder); errStatus != 0 {
		return ctx.Status(errStatus).JSON(models.APIResponse{
			Success: false,
			Message: errMsg,
		})
	}

	destBank, destAccount, destHolder, destErr := resolveRefundDestination(
		targetOrder,
		input.BankName,
		input.AccountNumber,
		input.AccountHolder,
		input.UseOriginalPaymentMethod,
	)
	if destErr != "" {
		return utils.ResponseBadRequest(ctx, destErr)
	}
	input.BankName = destBank
	input.AccountNumber = destAccount
	input.AccountHolder = destHolder

	refundRecord, err := c.repo.SubmitDirectUserRefund(ctx.Context(), targetOrder, &input)
	if err != nil {
		if errors.Is(err, repositories.ErrRefundAlreadyExists) || errors.Is(err, repositories.ErrTicketInvalid) {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Data pesanan tidak ditemukan")
		}
		return utils.ResponseInternalError(ctx, "Gagal menyimpan pengajuan refund", err)
	}

	return utils.ResponseCreated(ctx, "Pengajuan refund berhasil dikirim tanpa OTP tambahan. Tim kami akan memproses pengembalian dana Anda.", refundRecord)
}

func (c *RefundController) AdminBatchRefundByEvent(ctx *fiber.Ctx) error {
	eventID := strings.TrimSpace(ctx.Params("id"))
	if eventID == "" {
		return utils.ResponseBadRequest(ctx, "ID konser wajib diisi")
	}

	result, processedOrders, err := c.repo.BatchRefundByEventID(ctx.Context(), eventID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Konser tidak ditemukan")
		}
		if strings.Contains(err.Error(), "dibatalkan") {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		return utils.ResponseInternalError(ctx, "Gagal memproses batch refund konser", err)
	}

	for _, ord := range processedOrders {
		services.SendRefundStatusNotificationEmail(
			ord.UserEmail,
			ord.OrderCode,
			"APPROVED",
			"Batch refund otomatis pembatalan konser",
			ord.TotalPrice,
		)
	}

	return utils.ResponseOK(ctx, "Batch refund massal berhasil diproses", result)
}

func (c *RefundController) WithdrawRefund(ctx *fiber.Ctx) error {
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
		guestEmail = strings.TrimSpace(strings.ToLower(authenticatedUserEmail))
	} else {
		var req models.WithdrawRefundRequest
		_ = ctx.BodyParser(&req)
		guestEmail = strings.TrimSpace(strings.ToLower(req.Email))
	}

	if authenticatedUserID == "" && guestEmail == "" {
		return utils.ResponseBadRequest(ctx, "Email pemesan atau sesi login diperlukan untuk membatalkan pengajuan refund.")
	}

	withdrawn, err := c.repo.WithdrawRefund(ctx.Context(), orderCode, authenticatedUserID, guestEmail)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pengajuan refund untuk pesanan ini tidak ditemukan")
		}
		if errors.Is(err, repositories.ErrOrderNotOwned) {
			return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
				Success: false,
				Message: "Pengajuan refund ini tidak cocok dengan akun atau email Anda.",
			})
		}
		if errors.Is(err, repositories.ErrRefundCannotBeWithdrawn) {
			return utils.ResponseBadRequest(ctx, err.Error())
		}
		return utils.ResponseInternalError(ctx, "Gagal membatalkan pengajuan refund", err)
	}

	return utils.ResponseOK(ctx, "Pengajuan refund berhasil dibatalkan. Tiket Anda kembali aktif dan dapat digunakan untuk konser.", withdrawn)
}
