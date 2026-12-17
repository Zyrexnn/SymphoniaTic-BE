package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/controllers"
	"github.com/Zyrexnn/SymphoniaTic-be/middleware"
	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/Zyrexnn/SymphoniaTic-be/utils"
	"github.com/gofiber/fiber/v2"
)

func setupRefundControllerTest(mockRefundRepo *repositories.MockRefundRepository, mockOrderRepo *repositories.MockOrderRepository) *fiber.App {
	app := fiber.New()
	ctrl := controllers.NewRefundControllerWithOrderRepo(mockRefundRepo, mockOrderRepo)

	api := app.Group("/api/v1")
	api.Post("/refunds/request-otp", ctrl.RequestRefundOTP)
	api.Post("/refunds/submit", ctrl.SubmitRefund)
	api.Post("/refunds/status", ctrl.GetRefundStatus)
	api.Post("/refunds/:orderCode/withdraw", ctrl.WithdrawRefund)

	admin := api.Group("/admin/refunds")
	admin.Get("", ctrl.AdminGetAllRefunds)
	admin.Patch("/:id/status", ctrl.AdminUpdateRefundStatus)

	userGroup := api.Group("/user", middleware.RequireUserAuth)
	userGroup.Post("/orders/:orderCode/refund", ctrl.SubmitUserRefund)
	userGroup.Post("/orders/:orderCode/refund/withdraw", ctrl.WithdrawRefund)

	return app
}

func TestRefundController_RequestRefundOTP(t *testing.T) {
	t.Run("Sukses (200 OK) saat order valid dan email cocok", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:         "ord-ref-01",
					OrderCode:  "SYM-123456",
					UserEmail:  "user@example.com",
					TotalPrice: 750000,
					Status:     "ISSUED",
				}, nil
			},
		}

		mockRefundRepo := &repositories.MockRefundRepository{
			RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
				return nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-123456",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Status tidak sesuai: ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
			t.Fatalf("Gagal mendecode response body: %v", err)
		}
		if !apiResp.Success {
			t.Fatalf("Ekspektasi success bernilai true")
		}
	})

	t.Run("Gagal (400 Bad Request) saat order code atau email kosong", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{}
		mockOrderRepo := &repositories.MockOrderRepository{}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)

		payload := models.RequestRefundOTPInput{
			OrderCode: "",
			UserEmail: "",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (404 Not Found) saat order code tidak ditemukan", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return nil, repositories.ErrNotFound
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-NOTFOUND",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("Status tidak sesuai: ekspektasi 404 Not Found, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (401 Unauthorized) saat email tidak cocok dengan pesanan", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					OrderCode: "SYM-123456",
					UserEmail: "owner@example.com",
					Status:    "ISSUED",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-123456",
			UserEmail: "stranger@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("Status tidak sesuai: ekspektasi 401 Unauthorized, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) saat tiket sudah CHECKED_IN", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					OrderCode: "SYM-123456",
					UserEmail: "user@example.com",
					Status:    "CHECKED_IN",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-123456",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) saat pengajuan refund kurang dari 24 jam sebelum konser", func(t *testing.T) {
		soonConcert := time.Now().Add(5 * time.Hour)
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					OrderCode: "SYM-123456",
					UserEmail: "user@example.com",
					Status:    "ISSUED",
					Date:      soonConcert.Format("2006-01-02"),
					EventTime: soonConcert.Format("15:04 WIB"),
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-123456",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request untuk H-5 jam, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (429 Too Many Requests) saat permohonan OTP masih dalam masa cooldown 60 detik", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					OrderCode: "SYM-123456",
					UserEmail: "user@example.com",
					Status:    "ISSUED",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
				return repositories.ErrOTPCooldown
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-123456",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("Status tidak sesuai: ekspektasi 429 Too Many Requests, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if apiResp.Message != "Mohon tunggu 60 detik sebelum meminta kode OTP refund baru" {
			t.Fatalf("Pesan respons tidak sesuai: dapat %s", apiResp.Message)
		}
	})

	t.Run("Sukses (200 OK) saat status tiket REMINDED", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:         "ord-reminded-01",
					OrderCode:  "SYM-123456",
					UserEmail:  "user@example.com",
					TotalPrice: 750000,
					Status:     "REMINDED",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
				return nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.RequestRefundOTPInput{
			OrderCode: "SYM-123456",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Status tidak sesuai: ekspektasi 200 OK untuk tiket REMINDED, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_SubmitRefund(t *testing.T) {
	t.Run("Sukses (200 OK) saat OTP valid dan data lengkap", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{
					ID:           "rf-001",
					OrderCode:    input.OrderCode,
					UserEmail:    input.UserEmail,
					RefundAmount: 500000,
					Status:       "PENDING",
				}, nil
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-123456", OrderCode: code, UserEmail: "user@example.com",
					Status: "ISSUED", Date: "31 Desember 2099", EventTime: "19:00 WIB", EventStatus: "SCHEDULED",
				}, nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.SubmitRefundInput{
			OrderCode:     "SYM-123456",
			UserEmail:     "user@example.com",
			OTPCode:       "888999",
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Budi Santoso",
			Reason:        "Ada tugas mendadak ke luar kota",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Status tidak sesuai: ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
			t.Fatalf("Gagal mendecode response body: %v", err)
		}
		if !apiResp.Success {
			t.Fatalf("Ekspektasi success bernilai true")
		}
	})

	t.Run("Gagal (400 Bad Request) saat OTP salah atau kedaluwarsa", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				return nil, repositories.ErrOTPInvalid
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-123456", OrderCode: code, UserEmail: "user@example.com",
					Status: "ISSUED", Date: "31 Desember 2099", EventTime: "19:00 WIB", EventStatus: "SCHEDULED",
				}, nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.SubmitRefundInput{
			OrderCode:     "SYM-123456",
			UserEmail:     "user@example.com",
			OTPCode:       "000000",
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Budi Santoso",
			Reason:        "Alasan pembatalan",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) saat kolom formulir tidak lengkap", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{}
		mockOrderRepo := &repositories.MockOrderRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.SubmitRefundInput{
			OrderCode: "SYM-123456",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) saat batas percobaan verifikasi OTP terlampaui", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				return nil, repositories.ErrOTPMaxExceed
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-123456", OrderCode: code, UserEmail: "user@example.com",
					Status: "ISSUED", Date: "31 Desember 2099", EventTime: "19:00 WIB", EventStatus: "SCHEDULED",
				}, nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.SubmitRefundInput{
			OrderCode:     "SYM-123456",
			UserEmail:     "user@example.com",
			OTPCode:       "111111",
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Budi Santoso",
			Reason:        "Alasan pembatalan",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if apiResp.Message != "Batas percobaan verifikasi OTP telah terlampaui. Silakan minta kode OTP baru" {
			t.Fatalf("Pesan respons tidak sesuai: dapat %s", apiResp.Message)
		}
	})

	t.Run("Gagal (400 Bad Request) saat kode OTP salah dan memberitahu sisa percobaan", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				return nil, &repositories.ErrOTPWrongCode{RemainingAttempts: 3}
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-123456", OrderCode: code, UserEmail: "user@example.com",
					Status: "ISSUED", Date: "31 Desember 2099", EventTime: "19:00 WIB", EventStatus: "SCHEDULED",
				}, nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.SubmitRefundInput{
			OrderCode:     "SYM-123456",
			UserEmail:     "user@example.com",
			OTPCode:       "999999",
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Budi Santoso",
			Reason:        "Alasan pembatalan",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if apiResp.Message != "Kode OTP salah. Sisa percobaan: 3" {
			t.Fatalf("Pesan respons tidak sesuai: dapat %s", apiResp.Message)
		}
	})
}

func TestRefundController_SubmitRefundRevalidatesEligibility(t *testing.T) {
	mockOrderRepo := &repositories.MockOrderRepository{
		GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
			return &models.OrderRecord{
				ID: "ord-old", OrderCode: code, UserEmail: "user@example.com",
				Status: "ISSUED", Date: "01 Januari 2020", EventTime: "19:00 WIB", EventStatus: "SCHEDULED",
			}, nil
		},
	}
	submitCalled := false
	mockRefundRepo := &repositories.MockRefundRepository{
		SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
			submitCalled = true
			return &models.RefundRequestRecord{ID: "rf-1", Status: "PENDING"}, nil
		},
	}
	app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
	body := `{"orderCode":"SYM-OLD","userEmail":"user@example.com","otpCode":"123456","bankName":"Bank BCA","accountNumber":"123","accountHolder":"User"}`
	req := httptest.NewRequest("POST", "/api/v1/refunds/submit", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("ekspektasi 400, dapat %d", resp.StatusCode)
	}
	if submitCalled {
		t.Fatal("repo SubmitRefund tidak boleh dipanggil untuk order tidak layak")
	}
}

func TestRefundController_GetRefundStatus(t *testing.T) {
	t.Run("Sukses (200 OK) saat permohonan refund ditemukan", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			GetRefundStatusFunc: func(ctx context.Context, orderCode, userEmail string) (*models.RefundRequestRecord, string, error) {
				return &models.RefundRequestRecord{
					ID:           "rf-001",
					OrderCode:    orderCode,
					UserEmail:    userEmail,
					Status:       "APPROVED",
					RefundAmount: 500000,
				}, "REFUND_REQUESTED", nil
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.CheckRefundStatusRequest{
			OrderCode: "SYM-123456",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/status", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Status tidak sesuai: ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
			t.Fatalf("Gagal mendecode response body: %v", err)
		}
		if !apiResp.Success {
			t.Fatalf("Ekspektasi success bernilai true")
		}
	})

	t.Run("Gagal (404 Not Found) saat data refund tidak ditemukan", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			GetRefundStatusFunc: func(ctx context.Context, orderCode, userEmail string) (*models.RefundRequestRecord, string, error) {
				return nil, "", repositories.ErrNotFound
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.CheckRefundStatusRequest{
			OrderCode: "SYM-NOTFOUND",
			UserEmail: "user@example.com",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/refunds/status", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("Status tidak sesuai: ekspektasi 404 Not Found, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_AdminUpdateRefundStatus(t *testing.T) {
	t.Run("Sukses (200 OK) saat status diubah ke APPROVED", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			UpdateRefundStatusFunc: func(ctx context.Context, refundID, newStatus, adminNote string) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{
					ID:           refundID,
					OrderCode:    "SYM-123456",
					UserEmail:    "user@example.com",
					RefundAmount: 500000,
					Status:       newStatus,
					AdminNote:    adminNote,
				}, nil
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.UpdateRefundStatusRequest{
			Status:    "APPROVED",
			AdminNote: "Pengajuan disetujui, dana akan ditransfer dalam 2 hari kerja.",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("PATCH", "/api/v1/admin/refunds/rf-001/status", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Status tidak sesuai: ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) saat status tidak valid", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{}
		mockOrderRepo := &repositories.MockOrderRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.UpdateRefundStatusRequest{
			Status:    "INVALID_STATUS",
			AdminNote: "Catatan",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("PATCH", "/api/v1/admin/refunds/rf-001/status", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Status tidak sesuai: ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (404 Not Found) saat ID refund tidak ditemukan", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			UpdateRefundStatusFunc: func(ctx context.Context, refundID, newStatus, adminNote string) (*models.RefundRequestRecord, error) {
				return nil, repositories.ErrNotFound
			},
		}
		mockOrderRepo := &repositories.MockOrderRepository{}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		payload := models.UpdateRefundStatusRequest{
			Status:    "APPROVED",
			AdminNote: "Disetujui",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("PATCH", "/api/v1/admin/refunds/rf-nonexistent/status", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("Status tidak sesuai: ekspektasi 404 Not Found, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_SubmitUserRefund(t *testing.T) {
	t.Setenv("JWT_SECRET", "symphoniatic-test-jwt-secret-key-min-32")

	memberToken, err := utils.GenerateUserToken("usr-101", "member@example.com", "USER")
	if err != nil {
		t.Fatalf("Gagal membuat token member: %v", err)
	}

	t.Run("Sukses (201 Created) pengajuan refund 1-klik untuk member pemilik pesanan", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:         "ord-101",
					OrderCode:  "SYM-MEM101",
					UserID:     "usr-101",
					UserEmail:  "member@example.com",
					TotalPrice: 450000,
					Status:     "ISSUED",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{
					ID:           "rf-direct-1",
					OrderID:      order.ID,
					OrderCode:    order.OrderCode,
					UserEmail:    order.UserEmail,
					BankName:     input.BankName,
					RefundAmount: order.TotalPrice,
					Status:       "PENDING",
				}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)

		payload := models.SubmitUserRefundInput{
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Anggota Simfoni",
			Reason:        "Berhalangan hadir karena tugas luar kota",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-MEM101/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Ekspektasi 201 Created, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (403 Forbidden) jika pesanan milik akun lain", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:        "ord-999",
					OrderCode: "SYM-OTHER",
					UserID:    "usr-other",
					UserEmail: "other@example.com",
					Status:    "ISSUED",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)

		payload := models.SubmitUserRefundInput{
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Penyerobot",
			Reason:        "Tes",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-OTHER/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("Ekspektasi 403 Forbidden, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) jika tiket sudah check-in", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:        "ord-checked",
					OrderCode: "SYM-CHK01",
					UserID:    "usr-101",
					UserEmail: "member@example.com",
					Status:    "CHECKED_IN",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)

		payload := models.SubmitUserRefundInput{
			BankName:      "Mandiri",
			AccountNumber: "999888777",
			AccountHolder: "Anggota",
			Reason:        "Tes",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-CHK01/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) jika kolom rekening bank kosong", func(t *testing.T) {
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, &repositories.MockOrderRepository{})

		payload := models.SubmitUserRefundInput{BankName: "BCA"}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-MEM101/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) jika pengajuan refund sudah pernah diajukan", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:        "ord-101",
					OrderCode: "SYM-MEM101",
					UserID:    "usr-101",
					UserEmail: "member@example.com",
					Status:    "ISSUED",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				return nil, repositories.ErrRefundAlreadyExists
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)

		payload := models.SubmitUserRefundInput{
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Anggota Simfoni",
			Reason:        "Jadwal bentrok",
		}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-MEM101/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_EventDisruptionBypass(t *testing.T) {
	memberToken, _ := utils.GenerateUserToken("usr-101", "member@example.com", "Anggota Simfoni")
	nearConcertDate := time.Now().Add(2 * time.Hour).Format("2006-01-02")
	nearConcertTime := time.Now().Add(2 * time.Hour).Format("15:04")

	t.Run("Bypass batas 24 jam berhasil (201 Created) saat event CANCELLED", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:          "ord-cancel-1",
					OrderCode:   "SYM-CANCEL1",
					UserID:      "usr-101",
					UserEmail:   "member@example.com",
					EventStatus: "CANCELLED",
					Date:        nearConcertDate,
					EventTime:   nearConcertTime,
					Status:      "ISSUED",
					TotalPrice:  500000,
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{ID: "ref-1", OrderCode: order.OrderCode, Status: "PENDING"}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitUserRefundInput{
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Anggota Simfoni",
			Reason:        "Konser dibatalkan penyelenggara",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-CANCEL1/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Ekspektasi 201 Created saat event CANCELLED, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Bypass batas 24 jam berhasil (201 Created) saat event RESCHEDULED", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:          "ord-resched-1",
					OrderCode:   "SYM-RESCH1",
					UserID:      "usr-101",
					UserEmail:   "member@example.com",
					EventStatus: "RESCHEDULED",
					Date:        nearConcertDate,
					EventTime:   nearConcertTime,
					Status:      "ISSUED",
					TotalPrice:  500000,
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{ID: "ref-2", OrderCode: order.OrderCode, Status: "PENDING"}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitUserRefundInput{
			BankName:      "Mandiri",
			AccountNumber: "9876543210",
			AccountHolder: "Anggota Simfoni",
			Reason:        "Tidak bisa hadir di jadwal baru",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-RESCH1/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Ekspektasi 201 Created saat event RESCHEDULED, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Tetap ditolak (400 Bad Request) saat event CANCELLED tetapi tiket sudah CHECKED_IN", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:          "ord-used-1",
					OrderCode:   "SYM-USED1",
					UserID:      "usr-101",
					UserEmail:   "member@example.com",
					EventStatus: "CANCELLED",
					Status:      "CHECKED_IN",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitUserRefundInput{
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Anggota Simfoni",
			Reason:        "Konser dibatalkan",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-USED1/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request untuk tiket CHECKED_IN, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Tetap ditolak (400 Bad Request) saat event SCHEDULED dan konser < 24 jam", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:          "ord-sched-1",
					OrderCode:   "SYM-SCHED1",
					UserID:      "usr-101",
					UserEmail:   "member@example.com",
					EventStatus: "SCHEDULED",
					Date:        nearConcertDate,
					EventTime:   nearConcertTime,
					Status:      "ISSUED",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitUserRefundInput{
			BankName:      "BCA",
			AccountNumber: "1234567890",
			AccountHolder: "Anggota Simfoni",
			Reason:        "Berubah pikiran",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-SCHED1/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request untuk event SCHEDULED < 24 jam, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_AdminBatchRefundByEvent(t *testing.T) {
	t.Run("Sukses (200 OK) memproses batch refund konser batal", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			BatchRefundByEventIDFunc: func(ctx context.Context, eventID string) (*models.BatchRefundResult, []models.OrderRecord, error) {
				return &models.BatchRefundResult{
						EventID:           eventID,
						ProcessedCount:    2,
						SkippedCount:      1,
						TotalRefundAmount: 1500000,
					}, []models.OrderRecord{
						{OrderCode: "SYM-1", UserEmail: "a@example.com", TotalPrice: 750000},
						{OrderCode: "SYM-2", UserEmail: "b@example.com", TotalPrice: 750000},
					}, nil
			},
		}
		app := fiber.New()
		ctrl := controllers.NewRefundControllerWithOrderRepo(mockRefundRepo, &repositories.MockOrderRepository{})
		app.Post("/api/v1/admin/events/:id/batch-refund", ctrl.AdminBatchRefundByEvent)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/events/evt-1/batch-refund", nil)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Gagal (400 Bad Request) jika konser belum dibatalkan", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			BatchRefundByEventIDFunc: func(ctx context.Context, eventID string) (*models.BatchRefundResult, []models.OrderRecord, error) {
				return nil, nil, errors.New("batch refund hanya dapat dijalankan untuk konser yang sudah dibatalkan")
			},
		}
		app := fiber.New()
		ctrl := controllers.NewRefundControllerWithOrderRepo(mockRefundRepo, &repositories.MockOrderRepository{})
		app.Post("/api/v1/admin/events/:id/batch-refund", ctrl.AdminBatchRefundByEvent)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/events/evt-1/batch-refund", nil)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_SmartRefundPaymentMethod(t *testing.T) {
	t.Setenv("JWT_SECRET", "symphoniatic-test-jwt-secret-key-min-32")
	memberToken, err := utils.GenerateUserToken("usr-201", "member@example.com", "USER")
	if err != nil {
		t.Fatalf("Gagal membuat token member: %v", err)
	}

	t.Run("RequestRefundOTP mengembalikan metadata metode pembayaran awal E-Wallet", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:                   "ord-ewallet-1",
					OrderCode:            "SYM-EW001",
					UserEmail:            "guest@example.com",
					UserName:             "Budi Santoso",
					TotalPrice:           450000,
					Status:               "ISSUED",
					PaymentMethod:        "GOPAY",
					PaymentAccount:       "081234567890",
					PaymentAccountHolder: "Budi Santoso",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
				return nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.RequestRefundOTPInput{
			OrderCode: "SYM-EW001",
			UserEmail: "guest@example.com",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}

		var apiResp models.APIResponse
		if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
			t.Fatalf("Gagal decode response: %v", err)
		}
		dataMap, ok := apiResp.Data.(map[string]interface{})
		if !ok {
			t.Fatalf("Data response bukan map: %#v", apiResp.Data)
		}
		if dataMap["paymentMethod"] != "GOPAY" {
			t.Fatalf("Ekspektasi paymentMethod GOPAY, dapat %v", dataMap["paymentMethod"])
		}
		if dataMap["paymentAccount"] != "081234567890" {
			t.Fatalf("Ekspektasi paymentAccount 081234567890, dapat %v", dataMap["paymentAccount"])
		}
		if dataMap["canAutoFillFromPayment"] != true {
			t.Fatalf("Ekspektasi canAutoFillFromPayment true, dapat %v", dataMap["canAutoFillFromPayment"])
		}
	})

	t.Run("SubmitUserRefund sukses 1-klik dengan useOriginalPaymentMethod=true untuk order GOPAY", func(t *testing.T) {
		var capturedInput *models.SubmitUserRefundInput
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:                   "ord-ewallet-2",
					OrderCode:            "SYM-EW002",
					UserID:               "usr-201",
					UserEmail:            "member@example.com",
					UserName:             "Anggota Simfoni",
					TotalPrice:           500000,
					Status:               "ISSUED",
					PaymentMethod:        "GOPAY",
					PaymentAccount:       "081299998888",
					PaymentAccountHolder: "Anggota Simfoni",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				capturedInput = input
				return &models.RefundRequestRecord{
					ID:            "rf-ew-1",
					OrderCode:     order.OrderCode,
					BankName:      input.BankName,
					AccountNumber: input.AccountNumber,
					AccountHolder: input.AccountHolder,
					Status:        "PENDING",
				}, nil
			},
		}

		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitUserRefundInput{
			UseOriginalPaymentMethod: true,
			Reason:                   "Jadwal bentrok",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-EW002/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Ekspektasi 201 Created, dapat %d", resp.StatusCode)
		}
		if capturedInput == nil || capturedInput.BankName != "GoPay" || capturedInput.AccountNumber != "081299998888" || capturedInput.AccountHolder != "Anggota Simfoni" {
			t.Fatalf("Data tujuan refund tidak terisi dari metode bayar awal: %+v", capturedInput)
		}
	})

	t.Run("SubmitUserRefund gagal (400) dengan useOriginalPaymentMethod=true untuk order BCA_VA tanpa paymentAccount", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-va-1",
					OrderCode:     "SYM-VA001",
					UserID:        "usr-201",
					UserEmail:     "member@example.com",
					UserName:      "Anggota Simfoni",
					TotalPrice:    500000,
					Status:        "ISSUED",
					PaymentMethod: "BCA_VA",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitUserRefundInput{
			UseOriginalPaymentMethod: true,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-VA001/refund", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})

	t.Run("SubmitRefund guest memakai input manual saat useOriginalPaymentMethod=false meski order GOPAY", func(t *testing.T) {
		var capturedInput *models.SubmitRefundInput
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:                   "ord-ewallet-3",
					OrderCode:            "SYM-EW003",
					UserEmail:            "guest@example.com",
					UserName:             "Budi",
					Status:               "ISSUED",
					PaymentMethod:        "GOPAY",
					PaymentAccount:       "081234567890",
					PaymentAccountHolder: "Budi",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				capturedInput = input
				return &models.RefundRequestRecord{
					ID:            "rf-manual-1",
					OrderCode:     input.OrderCode,
					BankName:      input.BankName,
					AccountNumber: input.AccountNumber,
					AccountHolder: input.AccountHolder,
					Status:        "PENDING",
				}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitRefundInput{
			OrderCode:                "SYM-EW003",
			UserEmail:                "guest@example.com",
			OTPCode:                  "123456",
			BankName:                 "Bank BCA",
			AccountNumber:            "9876543210",
			AccountHolder:            "Siti Aminah",
			UseOriginalPaymentMethod: false,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
		if capturedInput == nil || capturedInput.BankName != "Bank BCA" || capturedInput.AccountNumber != "9876543210" || capturedInput.AccountHolder != "Siti Aminah" {
			t.Fatalf("Input manual tidak boleh tertimpa metode bayar awal: %+v", capturedInput)
		}
	})

	t.Run("SubmitRefund guest sukses dengan useOriginalPaymentMethod=true untuk order GOPAY", func(t *testing.T) {
		var capturedInput *models.SubmitRefundInput
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:                   "ord-ewallet-4",
					OrderCode:            "SYM-EW004",
					UserEmail:            "guest@example.com",
					UserName:             "Budi",
					Status:               "ISSUED",
					PaymentMethod:        "GOPAY",
					PaymentAccount:       "081234567890",
					PaymentAccountHolder: "Budi",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				capturedInput = input
				return &models.RefundRequestRecord{
					ID:            "rf-guest-auto",
					OrderCode:     input.OrderCode,
					BankName:      input.BankName,
					AccountNumber: input.AccountNumber,
					AccountHolder: input.AccountHolder,
					RefundAmount:  450000,
					Status:        "PENDING",
				}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitRefundInput{
			OrderCode:                "SYM-EW004",
			UserEmail:                "guest@example.com",
			OTPCode:                  "123456",
			UseOriginalPaymentMethod: true,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
		if capturedInput == nil || capturedInput.BankName != "GoPay" || capturedInput.AccountNumber != "081234567890" || capturedInput.AccountHolder != "Budi" {
			t.Fatalf("Data tujuan refund guest tidak terisi dari metode bayar awal: %+v", capturedInput)
		}
	})

	t.Run("SubmitRefund guest ditolak (401) jika email tidak cocok saat useOriginalPaymentMethod=true", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-va-sec",
					OrderCode:     "SYM-SEC01",
					UserEmail:     "pemilik@example.com",
					Status:        "ISSUED",
					PaymentMethod: "BCA_VA",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.SubmitRefundInput{
			OrderCode:                "SYM-SEC01",
			UserEmail:                "oranglain@example.com",
			OTPCode:                  "123456",
			UseOriginalPaymentMethod: true,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/submit", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("Ekspektasi 401 Unauthorized untuk email tidak cocok, dapat %d", resp.StatusCode)
		}
	})
}

func TestRefundController_WithdrawRefund(t *testing.T) {
	t.Setenv("JWT_SECRET", "symphoniatic-test-jwt-secret-key-min-32")
	userToken, err := utils.GenerateUserToken("usr-ref-1", "member@example.com", "USER")
	if err != nil {
		t.Fatalf("Gagal membuat token user: %v", err)
	}

	t.Run("WithdrawRefund sukses (200) mengembalikan status WITHDRAWN", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			WithdrawRefundFunc: func(ctx context.Context, orderCode, userID, guestEmail string) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{
					ID:        "rf-w1",
					OrderCode: orderCode,
					Status:    "WITHDRAWN",
				}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, &repositories.MockOrderRepository{})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-RF01/refund/withdraw", nil)
		req.Header.Set("Authorization", "Bearer "+userToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
	})

	t.Run("WithdrawRefund ditolak (400) jika refund sudah diproses admin", func(t *testing.T) {
		mockRefundRepo := &repositories.MockRefundRepository{
			WithdrawRefundFunc: func(ctx context.Context, orderCode, userID, guestEmail string) (*models.RefundRequestRecord, error) {
				return nil, repositories.ErrRefundCannotBeWithdrawn
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, &repositories.MockOrderRepository{})

		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/SYM-RF02/withdraw", bytes.NewBufferString(`{"email":"member@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})
}


func TestRefundController_DynamicDestination(t *testing.T) {
	t.Setenv("JWT_SECRET", "symphoniatic-test-jwt-secret-key-min-32")
	memberToken, err := utils.GenerateUserToken("usr-201", "member@example.com", "USER")
	if err != nil {
		t.Fatalf("Gagal membuat token member: %v", err)
	}

	t.Run("TestRefundController_RequestOTP_EWalletWithoutAccount", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-ew-noacc",
					OrderCode:     code,
					UserEmail:     "guest@example.com",
					UserName:      "Budi",
					TotalPrice:    450000,
					Status:        "ISSUED",
					PaymentMethod: "GOPAY",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
				return nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		bodyBytes, _ := json.Marshal(models.RequestRefundOTPInput{OrderCode: "SYM-EWNO1", UserEmail: "guest@example.com"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ekspektasi 200, dapat %d", resp.StatusCode)
		}
		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		dataMap := apiResp.Data.(map[string]interface{})
		if dataMap["canAutoFillFromPayment"] != false {
			t.Fatalf("ekspektasi canAutoFillFromPayment=false, dapat %v", dataMap["canAutoFillFromPayment"])
		}
		if dataMap["originalMethodIsEWallet"] != true {
			t.Fatalf("ekspektasi originalMethodIsEWallet=true, dapat %v", dataMap["originalMethodIsEWallet"])
		}
		if dataMap["needsAccountNumber"] != true {
			t.Fatalf("ekspektasi needsAccountNumber=true, dapat %v", dataMap["needsAccountNumber"])
		}
		if dataMap["defaultBankName"] != "GoPay" {
			t.Fatalf("ekspektasi defaultBankName=GoPay, dapat %v", dataMap["defaultBankName"])
		}
	})

	t.Run("TestRefundController_RequestOTP_NonEWallet", func(t *testing.T) {
		cases := []struct {
			method    string
			wantLabel string
		}{
			{"BCA_VA", "BCA Virtual Account"},
			{"QRIS", "QRIS"},
			{"MIDTRANS_SNAP", "Midtrans Snap"},
			{"FREE", "Gratis (Promo)"},
		}
		for _, tc := range cases {
			mockOrderRepo := &repositories.MockOrderRepository{
				GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
					return &models.OrderRecord{
						ID:            "ord-non-ew",
						OrderCode:     code,
						UserEmail:     "guest@example.com",
						UserName:      "Budi",
						Status:        "ISSUED",
						PaymentMethod: tc.method,
					}, nil
				},
			}
			mockRefundRepo := &repositories.MockRefundRepository{
				RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
					return nil
				},
			}
			app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
			bodyBytes, _ := json.Marshal(models.RequestRefundOTPInput{OrderCode: "SYM-NONEW", UserEmail: "guest@example.com"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/request-otp", bytes.NewBuffer(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, _ := app.Test(req, -1)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s: ekspektasi 200, dapat %d", tc.method, resp.StatusCode)
			}
			var apiResp models.APIResponse
			_ = json.NewDecoder(resp.Body).Decode(&apiResp)
			dataMap := apiResp.Data.(map[string]interface{})
			if dataMap["originalMethodIsEWallet"] != false || dataMap["needsAccountNumber"] != false {
				t.Fatalf("%s: ekspektasi originalMethodIsEWallet=false needsAccountNumber=false, dapat %+v", tc.method, dataMap)
			}
			if dataMap["paymentMethodLabel"] != tc.wantLabel {
				t.Fatalf("%s: ekspektasi label %q, dapat %v", tc.method, tc.wantLabel, dataMap["paymentMethodLabel"])
			}
		}
	})

	t.Run("TestSubmitUserRefund_OriginalEWalletWithTypedAccount", func(t *testing.T) {
		var captured *models.SubmitUserRefundInput
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-u1", OrderCode: code, UserID: "usr-201", UserEmail: "member@example.com",
					UserName: "Budi", Status: "ISSUED", PaymentMethod: "GOPAY",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				captured = input
				return &models.RefundRequestRecord{ID: "rf-1", OrderCode: order.OrderCode, BankName: input.BankName, AccountNumber: input.AccountNumber, AccountHolder: input.AccountHolder, Status: "PENDING"}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		body := `{"useOriginalPaymentMethod":true,"bankName":"Bank Palsu","accountNumber":"0812-3456-7890","accountHolder":"Budi"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-U1/refund", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("ekspektasi 201, dapat %d", resp.StatusCode)
		}
		if captured == nil || captured.BankName != "GoPay" || captured.AccountNumber != "081234567890" || captured.AccountHolder != "Budi" {
			t.Fatalf("input ke repo tidak sesuai: %+v", captured)
		}
	})

	t.Run("TestSubmitUserRefund_OriginalEWalletMissingAccount", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-u2", OrderCode: code, UserID: "usr-201", UserEmail: "member@example.com",
					UserName: "Budi", Status: "ISSUED", PaymentMethod: "GOPAY",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		body := `{"useOriginalPaymentMethod":true,"accountHolder":"Budi"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-U2/refund", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("ekspektasi 400, dapat %d", resp.StatusCode)
		}
		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		wantMsg := "Nomor GoPay wajib diisi untuk pengembalian ke metode pembayaran awal."
		if apiResp.Message != wantMsg {
			t.Fatalf("ekspektasi pesan %q, dapat %q", wantMsg, apiResp.Message)
		}
	})

	t.Run("TestSubmitUserRefund_OriginalEWalletLegacyStoredAccount", func(t *testing.T) {
		var captured *models.SubmitUserRefundInput
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-u3", OrderCode: code, UserID: "usr-201", UserEmail: "member@example.com",
					UserName: "Budi", Status: "ISSUED", PaymentMethod: "GOPAY", PaymentAccount: "081200000000",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				captured = input
				return &models.RefundRequestRecord{ID: "rf-3", OrderCode: order.OrderCode, BankName: input.BankName, AccountNumber: input.AccountNumber, AccountHolder: input.AccountHolder, Status: "PENDING"}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-U3/refund", strings.NewReader(`{"useOriginalPaymentMethod":true}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("ekspektasi 201, dapat %d", resp.StatusCode)
		}
		if captured == nil || captured.AccountNumber != "081200000000" {
			t.Fatalf("ekspektasi memakai akun tersimpan, dapat %+v", captured)
		}
	})

	t.Run("TestSubmitUserRefund_OriginalRejectedForNonEWallet", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-u4", OrderCode: code, UserID: "usr-201", UserEmail: "member@example.com",
					UserName: "Budi", Status: "ISSUED", PaymentMethod: "BCA_VA",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-U4/refund", strings.NewReader(`{"useOriginalPaymentMethod":true,"accountNumber":"1234567890"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+memberToken)
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("ekspektasi 400, dapat %d", resp.StatusCode)
		}
	})

	t.Run("TestSubmitUserRefund_OtherAccountValidation", func(t *testing.T) {
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-u5", OrderCode: code, UserID: "usr-201", UserEmail: "member@example.com",
					UserName: "Budi", Status: "ISSUED", PaymentMethod: "BCA_VA",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitDirectUserRefundFunc: func(ctx context.Context, order *models.OrderRecord, input *models.SubmitUserRefundInput) (*models.RefundRequestRecord, error) {
				return &models.RefundRequestRecord{ID: "rf-5", OrderCode: order.OrderCode, BankName: input.BankName, AccountNumber: input.AccountNumber, AccountHolder: input.AccountHolder, Status: "PENDING"}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)

		badReq := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-U5/refund", strings.NewReader(`{"useOriginalPaymentMethod":false,"bankName":"Bank BCA","accountNumber":"12ab","accountHolder":"Budi"}`))
		badReq.Header.Set("Content-Type", "application/json")
		badReq.Header.Set("Authorization", "Bearer "+memberToken)
		badResp, _ := app.Test(badReq, -1)
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("ekspektasi 400 untuk 12ab, dapat %d", badResp.StatusCode)
		}

		okReq := httptest.NewRequest(http.MethodPost, "/api/v1/user/orders/SYM-U5/refund", strings.NewReader(`{"useOriginalPaymentMethod":false,"bankName":"Bank BCA","accountNumber":"1234567890","accountHolder":"Budi"}`))
		okReq.Header.Set("Content-Type", "application/json")
		okReq.Header.Set("Authorization", "Bearer "+memberToken)
		okResp, _ := app.Test(okReq, -1)
		if okResp.StatusCode != http.StatusCreated {
			t.Fatalf("ekspektasi 201 untuk 1234567890, dapat %d", okResp.StatusCode)
		}
	})

	t.Run("TestSubmitRefund_Guest_OriginalEWalletWithTypedAccount", func(t *testing.T) {
		var captured *models.SubmitRefundInput
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID: "ord-g1", OrderCode: code, UserEmail: "guest@example.com",
					UserName: "Budi", Status: "ISSUED", PaymentMethod: "GOPAY",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			SubmitRefundFunc: func(ctx context.Context, input *models.SubmitRefundInput) (*models.RefundRequestRecord, error) {
				captured = input
				return &models.RefundRequestRecord{ID: "rf-g1", OrderCode: input.OrderCode, BankName: input.BankName, AccountNumber: input.AccountNumber, AccountHolder: input.AccountHolder, Status: "PENDING"}, nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		body := `{"orderCode":"SYM-G1","userEmail":"guest@example.com","otpCode":"123456","useOriginalPaymentMethod":true,"bankName":"Bank Palsu","accountNumber":"0812-3456-7890","accountHolder":"Budi"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/submit", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := app.Test(req, -1)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ekspektasi 200, dapat %d", resp.StatusCode)
		}
		if captured == nil || captured.BankName != "GoPay" || captured.AccountNumber != "081234567890" || captured.AccountHolder != "Budi" {
			t.Fatalf("input tamu ke repo tidak sesuai: %+v", captured)
		}
	})
}

func TestRefundController_DynamicRefundCutoffAndOTPTTL(t *testing.T) {
	t.Setenv("REFUND_CUTOFF_HOURS", "12")
	t.Setenv("REFUND_OTP_TTL_MINUTES", "15")

	wib := time.FixedZone("WIB", 7*3600)

	t.Run("Menolak pengajuan refund ketika jarak konser di bawah REFUND_CUTOFF_HOURS", func(t *testing.T) {
		nearConcert := time.Now().In(wib).Add(10 * time.Hour)
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:         "ord-near",
					OrderCode:  code,
					UserEmail:  "user@example.com",
					TotalPrice: 500000,
					Status:     "ISSUED",
					Date:       nearConcert.Format("2006-01-02"),
					EventTime:  nearConcert.Format("15:04") + " WIB",
				}, nil
			},
		}
		app := setupRefundControllerTest(&repositories.MockRefundRepository{}, mockOrderRepo)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/request-otp", strings.NewReader(`{"orderCode":"SYM-NEAR","userEmail":"user@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("ekspektasi 400 untuk konser 10 jam lagi (cutoff 12 jam), dapat %d", resp.StatusCode)
		}
		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if !strings.Contains(apiResp.Message, "maksimal 12 jam") {
			t.Fatalf("pesan error harus mencerminkan cutoff dinamis 12 jam, dapat: %s", apiResp.Message)
		}
	})

	t.Run("Mengizinkan pengajuan refund di atas REFUND_CUTOFF_HOURS dan menerapkan REFUND_OTP_TTL_MINUTES", func(t *testing.T) {
		okConcert := time.Now().In(wib).Add(18 * time.Hour)
		var capturedExpiry time.Time
		mockOrderRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:         "ord-ok",
					OrderCode:  code,
					UserEmail:  "user@example.com",
					TotalPrice: 500000,
					Status:     "ISSUED",
					Date:       okConcert.Format("2006-01-02"),
					EventTime:  okConcert.Format("15:04") + " WIB",
				}, nil
			},
		}
		mockRefundRepo := &repositories.MockRefundRepository{
			RequestRefundOTPFunc: func(ctx context.Context, orderCode, userEmail, otpCode string, expiresAt time.Time, refundAmount float64, orderID string) error {
				capturedExpiry = expiresAt
				return nil
			},
		}
		app := setupRefundControllerTest(mockRefundRepo, mockOrderRepo)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/refunds/request-otp", strings.NewReader(`{"orderCode":"SYM-OK18","userEmail":"user@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ekspektasi 200 untuk konser 18 jam lagi (cutoff 12 jam), dapat %d", resp.StatusCode)
		}
		remaining := time.Until(capturedExpiry)
		if remaining < 14*time.Minute || remaining > 16*time.Minute {
			t.Fatalf("ekspektasi OTP TTL sekitar 15 menit, dapat %v", remaining)
		}
	})
}
