package controllers

import (
	"errors"
	"log"
	"strings"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/Zyrexnn/SymphoniaTic-be/services"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/gofiber/fiber/v2"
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
