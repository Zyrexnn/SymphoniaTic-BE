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
	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/Zyrexnn/SymphoniaTic-be/services"
	"github.com/gofiber/fiber/v2"
)

type mockMidtransService struct {
	configured     bool
	isProduction   bool
	createSnapFunc func(ctx context.Context, order *models.OrderRecord) (*services.SnapTransactionResult, error)
	getStatusFunc  func(ctx context.Context, orderCode string) (*services.MidtransNotification, error)
	cancelTxFunc   func(ctx context.Context, orderCode string) error
	expireTxFunc   func(ctx context.Context, orderCode string) error
	verifySigFunc  func(notif *services.MidtransNotification) bool
}

func (m *mockMidtransService) IsConfigured() bool {
	return m.configured
}

func (m *mockMidtransService) IsProduction() bool {
	return m.isProduction
}

func (m *mockMidtransService) CreateSnapTransaction(ctx context.Context, order *models.OrderRecord) (*services.SnapTransactionResult, error) {
	if m.createSnapFunc != nil {
		return m.createSnapFunc(ctx, order)
	}
	return &services.SnapTransactionResult{
		Token:       "snap-mock-token",
		RedirectURL: "https://app.sandbox.midtrans.com/snap/v2/vtweb/snap-mock-token",
		ExpiredAt:   time.Now().Add(15 * time.Minute),
	}, nil
}

func (m *mockMidtransService) GetTransactionStatus(ctx context.Context, orderCode string) (*services.MidtransNotification, error) {
	if m.getStatusFunc != nil {
		return m.getStatusFunc(ctx, orderCode)
	}
	return nil, services.ErrMidtransTransactionNotFound
}

func (m *mockMidtransService) CancelTransaction(ctx context.Context, orderCode string) error {
	if m.cancelTxFunc != nil {
		return m.cancelTxFunc(ctx, orderCode)
	}
	return nil
}

func (m *mockMidtransService) ExpireTransaction(ctx context.Context, orderCode string) error {
	if m.expireTxFunc != nil {
		return m.expireTxFunc(ctx, orderCode)
	}
	return nil
}

func (m *mockMidtransService) VerifyNotificationSignature(notif *services.MidtransNotification) bool {
	if m.verifySigFunc != nil {
		return m.verifySigFunc(notif)
	}
	return true
}

func TestPaymentController_HandleMidtransNotification(t *testing.T) {
	t.Run("Menolak notifikasi dengan signature tidak valid (403 Forbidden)", func(t *testing.T) {
		var processedCalled bool
		mockRepo := &repositories.MockOrderRepository{
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				processedCalled = true
				return nil, false, nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured: true,
			verifySigFunc: func(notif *services.MidtransNotification) bool {
				return false
			},
		}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/payments/midtrans/notification", payCtrl.HandleMidtransNotification)

		body, _ := json.Marshal(services.MidtransNotification{
			OrderID:           "SYM-100001",
			StatusCode:        "200",
			GrossAmount:       "500000.00",
			TransactionStatus: "settlement",
			SignatureKey:      "salah",
		})
		req := httptest.NewRequest("POST", "/api/v1/payments/midtrans/notification", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("Ekspektasi 403 Forbidden, dapat %d", resp.StatusCode)
		}
		if processedCalled {
			t.Fatal("ProcessMidtransPaymentUpdate tidak boleh dipanggil saat signature tidak valid")
		}
	})

	t.Run("Menerima settlement valid dan memproses update idempoten (200 OK)", func(t *testing.T) {
		var processedCount int
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{ID: "ord-1", OrderCode: code, TotalPrice: 500000, Status: "PENDING_PAYMENT"}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				processedCount++
				return &models.OrderRecord{
					ID:        "ord-1",
					OrderCode: notif.OrderID,
					Status:    "ISSUED",
					UserEmail: "buyer@example.com",
				}, processedCount == 1, nil
			},
		}
		mockMidtrans := &mockMidtransService{configured: true}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/payments/midtrans/notification", payCtrl.HandleMidtransNotification)

		payload := services.MidtransNotification{
			OrderID:           "SYM-100001",
			StatusCode:        "200",
			GrossAmount:       "500000.00",
			TransactionStatus: "settlement",
			SignatureKey:      "valid-sig",
		}
		for i := 0; i < 2; i++ {
			body, _ := json.Marshal(payload)
			req := httptest.NewRequest("POST", "/api/v1/payments/midtrans/notification", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatalf("Gagal mengirim request #%d: %v", i+1, err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("Ekspektasi 200 OK pada request #%d, dapat %d", i+1, resp.StatusCode)
			}
		}
		if processedCount != 2 {
			t.Fatalf("Ekspektasi 2 panggilan repo, dapat %d", processedCount)
		}
	})

	t.Run("Menolak notifikasi dengan gross_amount tidak cocok (400)", func(t *testing.T) {
		processCalled := false
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{ID: "ord-1", OrderCode: code, TotalPrice: 150000, Status: "PENDING_PAYMENT"}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				processCalled = true
				return &models.OrderRecord{OrderCode: notif.OrderID, Status: "ISSUED"}, true, nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured: true,
			verifySigFunc: func(notif *services.MidtransNotification) bool { return true },
		}
		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/payments/midtrans/notification", payCtrl.HandleMidtransNotification)

		body := `{"order_id":"SYM-1","status_code":"200","gross_amount":"50000.00","transaction_status":"settlement","fraud_status":"accept"}`
		req := httptest.NewRequest("POST", "/api/v1/payments/midtrans/notification", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("ekspektasi 400, dapat %d", resp.StatusCode)
		}
		if processCalled {
			t.Fatal("ProcessMidtransPaymentUpdate tidak boleh dipanggil saat nominal tidak cocok")
		}
	})

	t.Run("gross_amount bulat dari order dengan promo persen diterima", func(t *testing.T) {
		promo := models.Promotion{DiscountType: "PERCENTAGE", DiscountVal: 12.5}
		subtotal := 350000.0
		discount := promo.CalculateDiscount(subtotal)
		totalPrice := subtotal - discount

		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{ID: "ord-p", OrderCode: code, TotalPrice: totalPrice, Status: "PENDING_PAYMENT"}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				return &models.OrderRecord{OrderCode: notif.OrderID, Status: "ISSUED", PaymentStatus: "settlement"}, true, nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured:    true,
			verifySigFunc: func(notif *services.MidtransNotification) bool { return true },
		}
		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/payments/midtrans/notification", payCtrl.HandleMidtransNotification)

		body := `{"order_id":"SYM-PROMO","status_code":"200","gross_amount":"306250.00","transaction_status":"settlement","fraud_status":"accept"}`
		req := httptest.NewRequest("POST", "/api/v1/payments/midtrans/notification", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
	})
}

func TestPaymentController_SyncOrderPaymentStatus(t *testing.T) {
	t.Run("Menyinkronkan order PENDING_PAYMENT menjadi ISSUED dari status Midtrans", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:        "ord-sync-1",
					OrderCode: code,
					Status:    "PENDING_PAYMENT",
					UserEmail: "buyer@example.com",
				}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				return &models.OrderRecord{
					ID:            "ord-sync-1",
					OrderCode:     notif.OrderID,
					Status:        "ISSUED",
					PaymentMethod: "BCA_VA",
					PaymentStatus: "settlement",
					UserEmail:     "buyer@example.com",
				}, true, nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured: true,
			getStatusFunc: func(ctx context.Context, orderCode string) (*services.MidtransNotification, error) {
				return &services.MidtransNotification{
					OrderID:           orderCode,
					StatusCode:        "200",
					GrossAmount:       "500000.00",
					TransactionStatus: "settlement",
					PaymentType:       "bank_transfer",
				}, nil
			},
		}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sync-payment", payCtrl.SyncOrderPaymentStatus)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-SYNC-01/sync-payment", nil)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}

		var apiResp struct {
			Success bool               `json:"success"`
			Data    models.OrderRecord `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
			t.Fatalf("Gagal decode response: %v", err)
		}
		if apiResp.Data.Status != "ISSUED" {
			t.Fatalf("Ekspektasi status ISSUED setelah sync, dapat %s", apiResp.Data.Status)
		}
	})

	t.Run("Tetap 200 PENDING_PAYMENT jika Midtrans mengembalikan 404 (belum pilih metode di Snap)", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:        "ord-sync-2",
					OrderCode: code,
					Status:    "PENDING_PAYMENT",
					SnapToken: "snap-tok-2",
				}, nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured: true,
			getStatusFunc: func(ctx context.Context, orderCode string) (*services.MidtransNotification, error) {
				return nil, services.ErrMidtransTransactionNotFound
			},
		}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sync-payment", payCtrl.SyncOrderPaymentStatus)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-SYNC-02/sync-payment", nil)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK saat belum ada transaksi di Midtrans, dapat %d", resp.StatusCode)
		}
	})
}

func TestOrderController_CreateOrder_WithMidtrans(t *testing.T) {
	t.Run("Total > 0 mengembalikan 201 PENDING_PAYMENT beserta snapToken", func(t *testing.T) {
		var savedToken string
		mockRepo := &repositories.MockOrderRepository{
			CreateOrderFunc: func(ctx context.Context, req *models.CreateOrderRequest, authenticatedUserID string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-mid-create-1",
					OrderCode:     "SYM-MID-01",
					UserName:      req.UserName,
					UserEmail:     req.UserEmail,
					Quantity:      req.Quantity,
					TotalPrice:    500000,
					Status:        "PENDING_PAYMENT",
					PaymentMethod: req.PaymentMethod,
				}, nil
			},
			SaveOrderSnapDataFunc: func(ctx context.Context, orderID, snapToken, redirectURL string, expiredAt *time.Time) error {
				savedToken = snapToken
				return nil
			},
		}
		mockMidtrans := &mockMidtransService{configured: true}

		app := fiber.New()
		orderCtrl := controllers.NewOrderControllerWithMidtrans(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders", orderCtrl.CreateOrder)

		body, _ := json.Marshal(models.CreateOrderRequest{
			UserName:         "Budi Santoso",
			UserEmail:        "budi@example.com",
			TicketCategoryID: "cat-vip",
			Quantity:         1,
			PaymentMethod:    "BCA_VA",
		})
		req := httptest.NewRequest("POST", "/api/v1/orders", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Ekspektasi 201 Created, dapat %d", resp.StatusCode)
		}
		if savedToken != "snap-mock-token" {
			t.Fatalf("Ekspektasi snap token tersimpan, dapat %q", savedToken)
		}

		var apiResp struct {
			Success bool               `json:"success"`
			Data    models.OrderRecord `json:"data"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if apiResp.Data.Status != "PENDING_PAYMENT" || apiResp.Data.SnapToken != "snap-mock-token" {
			t.Fatalf("Response order Midtrans tidak sesuai: %+v", apiResp.Data)
		}
	})

	t.Run("Gagal menghubungi Midtrans memanggil FailPendingOrder dan mengembalikan 502", func(t *testing.T) {
		var failedOrderID string
		mockRepo := &repositories.MockOrderRepository{
			CreateOrderFunc: func(ctx context.Context, req *models.CreateOrderRequest, authenticatedUserID string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-mid-fail-1",
					OrderCode:     "SYM-MID-FAIL",
					UserName:      req.UserName,
					UserEmail:     req.UserEmail,
					Quantity:      1,
					TotalPrice:    500000,
					Status:        "PENDING_PAYMENT",
					PaymentMethod: req.PaymentMethod,
				}, nil
			},
			FailPendingOrderFunc: func(ctx context.Context, orderID string) error {
				failedOrderID = orderID
				return nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured: true,
			createSnapFunc: func(ctx context.Context, order *models.OrderRecord) (*services.SnapTransactionResult, error) {
				return nil, errors.New("midtrans timeout")
			},
		}

		app := fiber.New()
		orderCtrl := controllers.NewOrderControllerWithMidtrans(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders", orderCtrl.CreateOrder)

		body, _ := json.Marshal(models.CreateOrderRequest{
			UserName:         "Budi Santoso",
			UserEmail:        "budi@example.com",
			TicketCategoryID: "cat-vip",
			Quantity:         1,
			PaymentMethod:    "BCA_VA",
		})
		req := httptest.NewRequest("POST", "/api/v1/orders", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("Ekspektasi 502 Bad Gateway, dapat %d", resp.StatusCode)
		}
		if failedOrderID != "ord-mid-fail-1" {
			t.Fatalf("FailPendingOrder wajib dipanggil untuk melepas inventori, dapat %q", failedOrderID)
		}
	})

	t.Run("Total == 0 (promo 100%) melewati Midtrans dan langsung ISSUED", func(t *testing.T) {
		var snapCalled bool
		mockRepo := &repositories.MockOrderRepository{
			CreateOrderFunc: func(ctx context.Context, req *models.CreateOrderRequest, authenticatedUserID string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:             "ord-free-1",
					OrderCode:      "SYM-FREE-01",
					UserName:       req.UserName,
					UserEmail:      req.UserEmail,
					Quantity:       1,
					TotalPrice:     0,
					DiscountAmount: 500000,
					PromoCode:      "GRATIS100",
					Status:         "ISSUED",
					PaymentMethod:  req.PaymentMethod,
				}, nil
			},
		}
		mockMidtrans := &mockMidtransService{
			configured: true,
			createSnapFunc: func(ctx context.Context, order *models.OrderRecord) (*services.SnapTransactionResult, error) {
				snapCalled = true
				return nil, nil
			},
		}

		app := fiber.New()
		orderCtrl := controllers.NewOrderControllerWithMidtrans(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders", orderCtrl.CreateOrder)

		body, _ := json.Marshal(models.CreateOrderRequest{
			UserName:         "Budi Santoso",
			UserEmail:        "budi@example.com",
			TicketCategoryID: "cat-vip",
			Quantity:         1,
			PromoCode:        "GRATIS100",
			PaymentMethod:    "BCA_VA",
		})
		req := httptest.NewRequest("POST", "/api/v1/orders", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Ekspektasi 201 Created, dapat %d", resp.StatusCode)
		}
		if snapCalled {
			t.Fatal("CreateSnapTransaction tidak boleh dipanggil saat totalPrice == 0")
		}
	})
}

func TestPaymentController_SimulateSandboxPayment(t *testing.T) {
	t.Run("Menolak simulasi bila ALLOW_SANDBOX_SIMULATION tidak true (403)", func(t *testing.T) {
		t.Setenv("ALLOW_SANDBOX_SIMULATION", "")
		mockRepo := &repositories.MockOrderRepository{}
		mockMidtrans := &mockMidtransService{configured: true, isProduction: false}
		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sandbox-simulate", payCtrl.SimulateSandboxPayment)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-SIM-01/sandbox-simulate", bytes.NewBufferString(`{"action":"settlement"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("request gagal: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("ekspektasi 403, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Menolak simulasi pada mode produksi (403 Forbidden)", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{}
		mockMidtrans := &mockMidtransService{configured: true, isProduction: true}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sandbox-simulate", payCtrl.SimulateSandboxPayment)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-PROD-1/sandbox-simulate", bytes.NewBufferString(`{"action":"settlement"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("Ekspektasi 403 Forbidden di mode produksi, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Simulasi settlement mengubah PENDING_PAYMENT menjadi ISSUED (200 OK)", func(t *testing.T) {
		t.Setenv("ALLOW_SANDBOX_SIMULATION", "true")
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-sim-1",
					OrderCode:     code,
					Status:        "PENDING_PAYMENT",
					PaymentMethod: "BCA_VA",
					TotalPrice:    500000,
					UserEmail:     "buyer@example.com",
				}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				if notif.TransactionStatus != "settlement" {
					t.Errorf("Ekspektasi TransactionStatus=settlement, dapat %s", notif.TransactionStatus)
				}
				return &models.OrderRecord{
					ID:            "ord-sim-1",
					OrderCode:     notif.OrderID,
					Status:        "ISSUED",
					PaymentMethod: "BCA_VA",
					PaymentStatus: "settlement",
					UserEmail:     "buyer@example.com",
				}, true, nil
			},
		}
		mockMidtrans := &mockMidtransService{configured: true, isProduction: false}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sandbox-simulate", payCtrl.SimulateSandboxPayment)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-SIM-01/sandbox-simulate", bytes.NewBufferString(`{"action":"settlement"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Simulasi expire memicu status EXPIRED (200 OK)", func(t *testing.T) {
		t.Setenv("ALLOW_SANDBOX_SIMULATION", "true")
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:        "ord-sim-2",
					OrderCode: code,
					Status:    "PENDING_PAYMENT",
				}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				if notif.TransactionStatus != "expire" {
					t.Errorf("Ekspektasi TransactionStatus=expire, dapat %s", notif.TransactionStatus)
				}
				return &models.OrderRecord{
					ID:            "ord-sim-2",
					OrderCode:     notif.OrderID,
					Status:        "EXPIRED",
					PaymentStatus: "expire",
				}, false, nil
			},
		}
		mockMidtrans := &mockMidtransService{configured: true, isProduction: false}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sandbox-simulate", payCtrl.SimulateSandboxPayment)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-SIM-02/sandbox-simulate", bytes.NewBufferString(`{"action":"expire"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
	})

	t.Run("settlement pada order MIDTRANS_SNAP menghasilkan metode BCA_VA", func(t *testing.T) {
		t.Setenv("ALLOW_SANDBOX_SIMULATION", "true")
		var capturedNotif *services.MidtransNotification
		mockRepo := &repositories.MockOrderRepository{
			GetOrderByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					ID:            "ord-sim-snap",
					OrderCode:     code,
					Status:        "PENDING_PAYMENT",
					PaymentMethod: models.PaymentMethodMidtransSnap,
					TotalPrice:    500000,
					UserEmail:     "buyer@example.com",
				}, nil
			},
			ProcessMidtransPaymentUpdateFunc: func(ctx context.Context, notif *services.MidtransNotification) (*models.OrderRecord, bool, error) {
				capturedNotif = notif
				return &models.OrderRecord{
					ID:            "ord-sim-snap",
					OrderCode:     notif.OrderID,
					Status:        "ISSUED",
					PaymentMethod: models.MapMidtransPaymentMethod(notif.PaymentType, notif.PrimaryBank(), models.PaymentMethodMidtransSnap),
					PaymentStatus: "settlement",
					UserEmail:     "buyer@example.com",
				}, true, nil
			},
		}
		mockMidtrans := &mockMidtransService{configured: true, isProduction: false}

		app := fiber.New()
		payCtrl := controllers.NewPaymentController(mockRepo, mockMidtrans)
		app.Post("/api/v1/orders/:orderCode/sandbox-simulate", payCtrl.SimulateSandboxPayment)

		req := httptest.NewRequest("POST", "/api/v1/orders/SYM-SIM-SNAP/sandbox-simulate", bytes.NewBufferString(`{"action":"settlement"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
		if capturedNotif == nil {
			t.Fatal("ProcessMidtransPaymentUpdate tidak terpanggil")
		}
		if capturedNotif.PaymentType != "bank_transfer" || capturedNotif.PrimaryBank() != "bca" {
			t.Fatalf("Ekspektasi PaymentType=bank_transfer bank=bca, dapat type=%q bank=%q", capturedNotif.PaymentType, capturedNotif.PrimaryBank())
		}

		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if !strings.Contains(apiResp.Message, "disimulasikan sebagai BCA Virtual Account") {
			t.Fatalf("Ekspektasi pesan menyebut disimulasikan sebagai BCA Virtual Account, dapat %q", apiResp.Message)
		}
	})
}
