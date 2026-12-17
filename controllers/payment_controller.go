package controllers

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/Zyrexnn/SymphoniaTic-be/services"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

type PaymentController struct {
	repo        repositories.OrderRepository
	midtransSvc services.MidtransService
}

func NewPaymentController(repo repositories.OrderRepository, midtransSvc services.MidtransService) *PaymentController {
	return &PaymentController{
		repo:        repo,
		midtransSvc: midtransSvc,
	}
}

// HandleMidtransNotification godoc
// @Summary Menerima webhook notifikasi pembayaran Midtrans
// @Description Memverifikasi signature SHA-512 Midtrans secara idempoten lalu memperbarui status pesanan, melepas inventori jika kedaluwarsa/dibatalkan, atau menerbitkan E-Ticket saat lunas.
// @Tags Public - Payments
// @Accept json
// @Produce json
// @Success 200 {object} models.APIResponse "Notifikasi berhasil diproses"
// @Failure 400 {object} models.APIResponse "Payload notifikasi tidak valid"
// @Failure 403 {object} models.APIResponse "Signature Midtrans tidak valid"
// @Router /payments/midtrans/notification [post]
func (c *PaymentController) HandleMidtransNotification(ctx *fiber.Ctx) error {
	if c.midtransSvc == nil || !c.midtransSvc.IsConfigured() {
		return ctx.Status(fiber.StatusServiceUnavailable).JSON(models.APIResponse{
			Success: false,
			Message: "Layanan pembayaran Midtrans belum aktif pada server.",
		})
	}

	var notif services.MidtransNotification
	if err := ctx.BodyParser(&notif); err != nil {
		return utils.ResponseBadRequest(ctx, "Format notifikasi pembayaran tidak valid")
	}

	notif.OrderID = strings.TrimSpace(notif.OrderID)
	if notif.OrderID == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan pada notifikasi wajib diisi")
	}

	if !c.midtransSvc.VerifyNotificationSignature(&notif) {
		log.Printf("[MIDTRANS-WEBHOOK] Penolakan signature tidak valid untuk order=%s status=%s", notif.OrderID, notif.TransactionStatus)
		return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
			Success: false,
			Message: "Signature notifikasi pembayaran tidak valid",
		})
	}

	existingOrder, orderErr := c.repo.GetOrderByCode(ctx.Context(), notif.OrderID)
	if orderErr != nil {
		if errors.Is(orderErr, repositories.ErrNotFound) {
			log.Printf("[MIDTRANS-WEBHOOK] Pesanan tidak ditemukan untuk order=%s status=%s", notif.OrderID, notif.TransactionStatus)
			return utils.ResponseOK(ctx, "Notifikasi diterima, namun pesanan tidak ditemukan pada sistem.", nil)
		}
		return utils.ResponseInternalError(ctx, "Gagal memverifikasi nominal pesanan", orderErr)
	}
	grossAmount, parseErr := strconv.ParseFloat(strings.TrimSpace(notif.GrossAmount), 64)
	if parseErr != nil || math.Abs(grossAmount-existingOrder.TotalPrice) > 0.01 {
		log.Printf("[MIDTRANS-WEBHOOK] Nominal tidak cocok order=%s gross=%s total=%.2f", notif.OrderID, notif.GrossAmount, existingOrder.TotalPrice)
		return utils.ResponseBadRequest(ctx, "Nominal pembayaran tidak sesuai dengan total pesanan")
	}

	orderRecord, justIssued, err := c.repo.ProcessMidtransPaymentUpdate(ctx.Context(), &notif)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			log.Printf("[MIDTRANS-WEBHOOK] Pesanan tidak ditemukan untuk order=%s status=%s", notif.OrderID, notif.TransactionStatus)
			return utils.ResponseOK(ctx, "Notifikasi diterima, namun pesanan tidak ditemukan pada sistem.", nil)
		}
		log.Printf("[MIDTRANS-WEBHOOK] Gagal memproses order=%s status=%s err=%v", notif.OrderID, notif.TransactionStatus, err)
		return utils.ResponseInternalError(ctx, "Gagal memproses notifikasi pembayaran", err)
	}

	log.Printf("[MIDTRANS-WEBHOOK] order=%s payment_type=%s tx_status=%s fraud=%s -> local_status=%s just_issued=%v",
		notif.OrderID, notif.PaymentType, notif.TransactionStatus, notif.FraudStatus, orderRecord.Status, justIssued)
	if strings.EqualFold(orderRecord.Status, "PAID_AFTER_CANCEL") {
		log.Printf("[MIDTRANS-LATE-PAYMENT] Pembayaran diterima setelah pesanan dibatalkan/kedaluwarsa order=%s; perlu tindak lanjut refund manual", orderRecord.OrderCode)
	}

	if justIssued && orderRecord != nil {
		services.SendETicketEmail(*orderRecord)
	}

	return utils.ResponseOK(ctx, "Notifikasi pembayaran berhasil diproses.", fiber.Map{
		"orderCode":     orderRecord.OrderCode,
		"status":        orderRecord.Status,
		"paymentStatus": orderRecord.PaymentStatus,
	})
}

// SyncOrderPaymentStatus godoc
// @Summary Sinkronisasi status pembayaran pesanan dari Midtrans
// @Description Memeriksa status pembayaran terbaru langsung ke server Midtrans agar transaksi tetap terverifikasi di lingkungan lokal maupun saat webhook tertunda.
// @Tags Public - Payments
// @Accept json
// @Produce json
// @Param orderCode path string true "Order Code (misal: SYM-XXXXXX)"
// @Success 200 {object} models.APIResponse{data=models.OrderRecord} "Status pembayaran pesanan terbaru"
// @Failure 400 {object} models.APIResponse "Kode pesanan wajib diisi"
// @Failure 404 {object} models.APIResponse "Pesanan tidak ditemukan"
// @Router /orders/{orderCode}/sync-payment [post]
func (c *PaymentController) SyncOrderPaymentStatus(ctx *fiber.Ctx) error {
	orderCode := strings.TrimSpace(ctx.Params("orderCode"))
	if orderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi")
	}

	orderRecord, err := c.repo.GetOrderByCode(ctx.Context(), orderCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan")
		}
		return utils.ResponseInternalError(ctx, "Gagal mengambil data pesanan", err)
	}

	if !strings.EqualFold(orderRecord.Status, "PENDING_PAYMENT") {
		return utils.ResponseOK(ctx, "Status pembayaran pesanan sudah final.", *orderRecord)
	}

	if c.midtransSvc == nil || !c.midtransSvc.IsConfigured() {
		return utils.ResponseOK(ctx, "Menunggu konfirmasi pembayaran.", *orderRecord)
	}

	midtransStatus, err := c.midtransSvc.GetTransactionStatus(ctx.Context(), orderRecord.OrderCode)
	if err != nil {
		if errors.Is(err, services.ErrMidtransTransactionNotFound) {
			return utils.ResponseOK(ctx, "Pembayaran belum diselesaikan di halaman Midtrans. Silakan pilih metode pembayaran dan selesaikan transaksi.", *orderRecord)
		}
		log.Printf("[MIDTRANS-SYNC] Gagal memeriksa status Midtrans order=%s err=%v", orderRecord.OrderCode, err)
		return ctx.Status(fiber.StatusBadGateway).JSON(models.APIResponse{
			Success: false,
			Message: "Gagal memeriksa status pembayaran ke server Midtrans. Silakan coba lagi sebentar lagi.",
		})
	}

	updatedOrder, justIssued, err := c.repo.ProcessMidtransPaymentUpdate(ctx.Context(), midtransStatus)
	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal memperbarui status pembayaran pesanan", err)
	}

	log.Printf("[MIDTRANS-SYNC] order=%s tx_status=%s payment_type=%s -> local_status=%s just_issued=%v",
		orderRecord.OrderCode, midtransStatus.TransactionStatus, midtransStatus.PaymentType, updatedOrder.Status, justIssued)

	if justIssued && updatedOrder != nil {
		services.SendETicketEmail(*updatedOrder)
	}

	message := "Status pembayaran berhasil diperbarui."
	switch strings.ToUpper(updatedOrder.Status) {
	case "ISSUED":
		message = "Pembayaran terverifikasi dan E-Ticket resmi telah terbit."
	case "PENDING_PAYMENT":
		message = "Pembayaran masih menunggu penyelesaian."
	case "EXPIRED":
		message = "Waktu pembayaran telah kedaluwarsa. Kuota dan kursi telah dilepaskan."
	case "CANCELLED":
		message = "Pembayaran dibatalkan. Kuota dan kursi telah dilepaskan."
	}

	return ctx.Status(fiber.StatusOK).JSON(models.APIResponse{
		Success: true,
		Message: message,
		Data:    *updatedOrder,
	})
}

type sandboxSimulateRequest struct {
	Action string `json:"action"`
}

// SimulateSandboxPayment godoc
// @Summary Simulasi pelunasan atau kedaluwarsa pembayaran (Khusus Sandbox)
// @Description Endpoint bantu pengujian lokal saat MIDTRANS_IS_PRODUCTION=false untuk menyimulasikan settlement, expire, atau cancel tanpa membuka simulator eksternal.
// @Tags Public - Payments
// @Accept json
// @Produce json
// @Param orderCode path string true "Order Code (misal: SYM-XXXXXX)"
// @Success 200 {object} models.APIResponse{data=models.OrderRecord} "Simulasi pembayaran berhasil"
// @Failure 400 {object} models.APIResponse "Status pesanan atau aksi tidak valid"
// @Failure 403 {object} models.APIResponse "Dinonaktifkan pada mode produksi"
// @Failure 404 {object} models.APIResponse "Pesanan tidak ditemukan"
// @Router /orders/{orderCode}/sandbox-simulate [post]
func (c *PaymentController) SimulateSandboxPayment(ctx *fiber.Ctx) error {
	if c.midtransSvc == nil || !c.midtransSvc.IsConfigured() {
		return ctx.Status(fiber.StatusServiceUnavailable).JSON(models.APIResponse{
			Success: false,
			Message: "Layanan pembayaran Midtrans belum dikonfigurasi pada server.",
		})
	}
	if c.midtransSvc.IsProduction() {
		return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
			Success: false,
			Message: "Simulasi pembayaran sandbox dinonaktifkan pada mode produksi.",
		})
	}
	if !isSandboxSimulationAllowed() {
		return ctx.Status(fiber.StatusForbidden).JSON(models.APIResponse{
			Success: false,
			Message: "Simulasi pembayaran sandbox dinonaktifkan. Setel ALLOW_SANDBOX_SIMULATION=true hanya pada lingkungan pengujian.",
		})
	}

	orderCode := strings.TrimSpace(ctx.Params("orderCode"))
	if orderCode == "" {
		return utils.ResponseBadRequest(ctx, "Kode pesanan wajib diisi")
	}

	var req sandboxSimulateRequest
	_ = ctx.BodyParser(&req)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "settlement"
	}
	if action != "settlement" && action != "expire" && action != "cancel" {
		return utils.ResponseBadRequest(ctx, "Aksi simulasi tidak valid. Gunakan settlement, expire, atau cancel.")
	}

	orderRecord, err := c.repo.GetOrderByCode(ctx.Context(), orderCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return utils.ResponseNotFound(ctx, "Pesanan tidak ditemukan")
		}
		return utils.ResponseInternalError(ctx, "Gagal mengambil data pesanan", err)
	}

	if !strings.EqualFold(orderRecord.Status, "PENDING_PAYMENT") {
		return utils.ResponseBadRequest(ctx, fmt.Sprintf("Simulasi hanya berlaku untuk pesanan PENDING_PAYMENT (status saat ini: %s).", orderRecord.Status))
	}

	notif := &services.MidtransNotification{
		OrderID:           orderRecord.OrderCode,
		StatusCode:        "200",
		GrossAmount:       fmt.Sprintf("%.2f", orderRecord.TotalPrice),
		TransactionID:     "sandbox-sim-" + uuid.NewString()[:8],
		TransactionStatus: action,
		FraudStatus:       "accept",
		PaymentType:       sandboxPaymentTypeFromMethod(orderRecord.PaymentMethod),
	}
	if bank := sandboxBankFromMethod(orderRecord.PaymentMethod); bank != "" {
		notif.VANumbers = []services.MidtransVANumber{{Bank: bank, VANumber: "88010" + orderRecord.OrderCode}}
	}

	updatedOrder, justIssued, err := c.repo.ProcessMidtransPaymentUpdate(ctx.Context(), notif)
	if err != nil {
		return utils.ResponseInternalError(ctx, "Gagal memproses simulasi pembayaran sandbox", err)
	}

	log.Printf("[MIDTRANS-SANDBOX-SIM] order=%s action=%s -> local_status=%s just_issued=%v",
		orderRecord.OrderCode, action, updatedOrder.Status, justIssued)

	if justIssued && updatedOrder != nil {
		services.SendETicketEmail(*updatedOrder)
	}

	message := "Simulasi pembayaran berhasil."
	switch action {
	case "settlement":
		if strings.EqualFold(strings.TrimSpace(orderRecord.PaymentMethod), models.PaymentMethodMidtransSnap) || strings.TrimSpace(orderRecord.PaymentMethod) == "" {
			message = "Simulasi Sandbox berhasil: Pembayaran disimulasikan sebagai BCA Virtual Account dan E-Ticket resmi telah terbit."
		} else {
			message = "Simulasi Sandbox berhasil: Pembayaran terverifikasi dan E-Ticket resmi telah terbit."
		}
	case "expire":
		message = "Simulasi Sandbox: Pembayaran kedaluwarsa. Kuota dan kursi telah dilepaskan."
	case "cancel":
		message = "Simulasi Sandbox: Pembayaran dibatalkan. Kuota dan kursi telah dilepaskan."
	}

	return ctx.Status(fiber.StatusOK).JSON(models.APIResponse{
		Success: true,
		Message: message,
		Data:    *updatedOrder,
	})
}

func isSandboxSimulationAllowed() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("ALLOW_SANDBOX_SIMULATION")), "true")
}

func sandboxPaymentTypeFromMethod(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "BCA_VA", "BNI_VA", "BRI_VA", models.PaymentMethodMidtransSnap, "":
		return "bank_transfer"
	case "MANDIRI_VA":
		return "echannel"
	case "GOPAY":
		return "gopay"
	case "QRIS":
		return "qris"
	case "CREDIT_CARD":
		return "credit_card"
	default:
		return ""
	}
}

func sandboxBankFromMethod(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "BCA_VA", models.PaymentMethodMidtransSnap, "":
		return "bca"
	case "BNI_VA":
		return "bni"
	case "BRI_VA":
		return "bri"
	default:
		return ""
	}
}
