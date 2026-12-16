package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
)

func TestTicketController_LookupEdgeCases(t *testing.T) {
	t.Run("Gagal (500 Internal Server Error) saat repository lookup gagal", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			LookupTicketByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
				return nil, errors.New("db timeout")
			},
		}

		app := setupOrderControllerTest(mockRepo)
		req := httptest.NewRequest("GET", "/api/v1/tickets/lookup?code=SYM-ERR500", nil)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("Ekspektasi 500 Internal Server Error, dapat %d", resp.StatusCode)
		}
	})
}

func TestTicketController_CheckInEdgeCases(t *testing.T) {
	t.Run("Sukses (200 OK) menerima kode dari field order_code dengan spasi", func(t *testing.T) {
		var receivedCode string
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				receivedCode = orderCode
				return &models.OrderRecord{
					ID:        "ord-ordercode",
					OrderCode: orderCode,
					Status:    "CHECKED_IN",
				}, nil
			},
		}

		app := setupOrderControllerTest(mockRepo)
		payload := models.CheckInRequest{OrderCode: "  SYM-ORDERCODE  "}
		bodyBytes, _ := json.Marshal(payload)

		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
		if receivedCode != "SYM-ORDERCODE" {
			t.Fatalf("Ekspektasi kode ter-trim 'SYM-ORDERCODE', dapat %q", receivedCode)
		}
	})

	t.Run("Sukses (200 OK) fallback menerima kode dari query parameter", func(t *testing.T) {
		var receivedCode string
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				receivedCode = orderCode
				return &models.OrderRecord{
					ID:        "ord-query",
					OrderCode: orderCode,
					Status:    "CHECKED_IN",
				}, nil
			},
		}

		app := setupOrderControllerTest(mockRepo)
		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin?code=SYM-QUERYCODE", nil)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
		if receivedCode != "SYM-QUERYCODE" {
			t.Fatalf("Ekspektasi kode 'SYM-QUERYCODE', dapat %q", receivedCode)
		}
	})

	t.Run("Gagal (400 Bad Request) ErrTicketAlreadyUsed dengan fallback UserName", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					OrderCode: "SYM-USED-USER",
					UserName:  "Andi Wijaya",
				}, repositories.ErrTicketAlreadyUsed
			},
		}

		app := setupOrderControllerTest(mockRepo)
		bodyBytes, _ := json.Marshal(models.CheckInRequest{Code: "SYM-USED-USER"})
		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if !strings.Contains(apiResp.Message, "Andi Wijaya") {
			t.Fatalf("Ekspektasi pesan fallback memuat UserName, dapat %q", apiResp.Message)
		}
	})

	t.Run("Gagal (400 Bad Request) ketika status tiket belum ISSUED (ErrTicketNotIssued)", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				return nil, repositories.ErrTicketNotIssued
			},
		}

		app := setupOrderControllerTest(mockRepo)
		bodyBytes, _ := json.Marshal(models.CheckInRequest{Code: "SYM-PENDING"})
		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if apiResp.Message != "Status tiket tidak valid untuk check-in" {
			t.Fatalf("Pesan respons tidak sesuai: %q", apiResp.Message)
		}
	})

	t.Run("Gagal (500 Internal Server Error) saat error database tak terduga", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				return nil, errors.New("unexpected db error")
			},
		}

		app := setupOrderControllerTest(mockRepo)
		bodyBytes, _ := json.Marshal(models.CheckInRequest{Code: "SYM-ERR"})
		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("Ekspektasi 500 Internal Server Error, dapat %d", resp.StatusCode)
		}
	})

	t.Run("Menyesuaikan totalCount saat Quantity lebih kecil dari CheckedInSeats", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				return &models.OrderRecord{
					OrderCode:      "SYM-QTY-FIX",
					Quantity:       0,
					CheckedInSeats: "A-1",
					Status:         "ISSUED",
				}, nil
			},
		}

		app := setupOrderControllerTest(mockRepo)
		bodyBytes, _ := json.Marshal(models.CheckInRequest{Code: "SYM-QTY-FIX"})
		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Ekspektasi 200 OK, dapat %d", resp.StatusCode)
		}
		var apiResp models.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiResp)
		if apiResp.Message != "Check-in kursi berhasil (1/1 tiket telah masuk)" {
			t.Fatalf("Pesan respons tidak sesuai: %q", apiResp.Message)
		}
	})

	t.Run("Gagal (400 Bad Request) saat check-in tiket dari konser yang dibatalkan meski BypassOpenGate true", func(t *testing.T) {
		mockRepo := &repositories.MockOrderRepository{
			CheckInTicketFunc: func(ctx context.Context, orderCode string, bypassOpenGate bool) (*models.OrderRecord, error) {
				return nil, repositories.ErrEventCancelled
			},
		}

		app := setupOrderControllerTest(mockRepo)
		bodyBytes, _ := json.Marshal(models.CheckInRequest{Code: "SYM-CANCELLED-EVT", BypassOpenGate: true})
		req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("Gagal mengirim HTTP request: %v", err)
		}
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Ekspektasi 400 Bad Request, dapat %d", resp.StatusCode)
		}
	})
}

func TestTicketController_LookupPublicSanitized(t *testing.T) {
	mockRepo := &repositories.MockOrderRepository{
		LookupTicketByCodeFunc: func(ctx context.Context, code string) (*models.OrderRecord, error) {
			return &models.OrderRecord{
				ID: "ord-1", OrderCode: code, EventTitle: "Simfoni", UserName: "Budi",
				UserEmail: "budi@example.com", UserID: "usr-1", Status: "ISSUED",
				PaymentAccount: "08123456789", PaymentAccountHolder: "Budi",
				SnapToken: "snap-token", SnapRedirectURL: "https://snap", MidtransTransactionID: "tx-1",
			}, nil
		},
	}
	app := setupOrderControllerTest(mockRepo)
	req := httptest.NewRequest("GET", "/api/v1/tickets/lookup?code=SYM-1", nil)
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	for _, forbidden := range []string{"userEmail", "userId", "paymentAccount", "paymentAccountHolder", "snapToken", "snapRedirectUrl", "midtransTransactionId", "budi@example.com"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("response publik membocorkan %q: %s", forbidden, string(raw))
		}
	}
}

func TestCheckInTicket_BypassOnlyAllowedInDevOrEnvFlag(t *testing.T) {
	var receivedBypass bool
	mockRepo := &repositories.MockOrderRepository{
		CheckInTicketFunc: func(ctx context.Context, orderCode string, bypass bool) (*models.OrderRecord, error) {
			receivedBypass = bypass
			return &models.OrderRecord{OrderCode: orderCode, Status: "CHECKED_IN"}, nil
		},
	}
	app := setupOrderControllerTest(mockRepo)
	body := `{"code":"SYM-1","bypassOpenGate":true}`

	t.Setenv("APP_ENV", "production")
	t.Setenv("ALLOW_FUTURE_CHECKIN", "false")
	req := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	_, _ = app.Test(req, -1)
	if receivedBypass {
		t.Fatal("bypass harus diabaikan di production")
	}

	t.Setenv("APP_ENV", "development")
	req2 := httptest.NewRequest("POST", "/api/v1/admin/tickets/checkin", strings.NewReader(body))
	req2.Header.Set("Content-Type", "application/json")
	_, _ = app.Test(req2, -1)
	if !receivedBypass {
		t.Fatal("bypass harus diteruskan di development")
	}
}
