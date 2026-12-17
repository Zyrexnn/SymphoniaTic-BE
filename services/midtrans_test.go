package services

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
)

func computeTestSignature(orderID, statusCode, grossAmount, secretKey string) string {
	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + secretKey))
	return hex.EncodeToString(sum[:])
}

func TestMidtransService_CreateSnapTransaction(t *testing.T) {
	var capturedAuth string
	var capturedPayload map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/snap/v1/transactions" {
			t.Errorf("Path tidak sesuai: dapat %s", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("Method tidak sesuai: dapat %s", r.Method)
		}
		capturedAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&capturedPayload); err != nil {
			t.Fatalf("Gagal decode request payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"token":        "snap-token-abc123",
			"redirect_url": "https://app.sandbox.midtrans.com/snap/v2/vtweb/snap-token-abc123",
		})
	}))
	defer server.Close()

	svc := NewMidtransService(MidtransConfig{
		ServerKey:          "SB-Mid-server-test-key",
		ClientKey:          "Mid-client-test-key",
		SignatureSecretKey: "Mid-sig-secret-test",
		SnapBaseURL:        server.URL,
		CoreBaseURL:        server.URL,
		ExpiryMinutes:      15,
	}, server.Client())

	order := &models.OrderRecord{
		ID:             "ord-001",
		OrderCode:      "SYM-998877",
		EventTitle:     "Malam Simfoni Beethoven",
		CategoryName:   "VIP Orchestra",
		Quantity:       2,
		TotalPrice:     850000,
		PromoCode:      "PROMO15",
		DiscountAmount: 150000,
		UserName:       "Budi Santoso",
		UserEmail:      "budi@example.com",
		PaymentMethod:  "MANDIRI_VA",
		PaymentAccount: "081234567890",
	}

	result, err := svc.CreateSnapTransaction(context.Background(), order)
	if err != nil {
		t.Fatalf("CreateSnapTransaction gagal: %v", err)
	}

	expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("SB-Mid-server-test-key:"))
	if capturedAuth != expectedAuth {
		t.Errorf("Authorization header salah: dapat %q, ekspektasi %q", capturedAuth, expectedAuth)
	}

	if result.Token != "snap-token-abc123" {
		t.Errorf("Snap token salah: dapat %q", result.Token)
	}
	if !strings.Contains(result.RedirectURL, "snap-token-abc123") {
		t.Errorf("Redirect URL salah: dapat %q", result.RedirectURL)
	}
	if result.ExpiredAt.Before(time.Now().Add(10 * time.Minute)) {
		t.Errorf("ExpiredAt terlalu pendek: %v", result.ExpiredAt)
	}

	txDetails := capturedPayload["transaction_details"].(map[string]interface{})
	if txDetails["order_id"] != "SYM-998877" {
		t.Errorf("order_id salah: %v", txDetails["order_id"])
	}
	if int64(txDetails["gross_amount"].(float64)) != 850000 {
		t.Errorf("gross_amount salah: %v", txDetails["gross_amount"])
	}

	items := capturedPayload["item_details"].([]interface{})
	var itemSum int64
	for _, rawItem := range items {
		item := rawItem.(map[string]interface{})
		itemSum += int64(item["price"].(float64)) * int64(item["quantity"].(float64))
	}
	if itemSum != 850000 {
		t.Errorf("Total item_details (%d) harus sama persis dengan gross_amount (850000)", itemSum)
	}

	expiry := capturedPayload["expiry"].(map[string]interface{})
	startTimeStr := expiry["start_time"].(string)
	if !strings.HasSuffix(startTimeStr, "+0700") {
		t.Errorf("expiry.start_time harus berakhiran +0700, dapat %q", startTimeStr)
	}
	if int(expiry["duration"].(float64)) != 15 || expiry["unit"].(string) != "minutes" {
		t.Errorf("expiry duration/unit salah: %v", expiry)
	}
}

func TestCreateSnapTransaction_NeverSendsEnabledPayments(t *testing.T) {
	var rawBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rawBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"token":        "snap-token-snapfirst",
			"redirect_url": "https://app.sandbox.midtrans.com/snap/v2/vtweb/snap-token-snapfirst",
		})
	}))
	defer server.Close()

	svc := NewMidtransService(MidtransConfig{
		ServerKey:   "SB-Mid-server-test-key",
		SnapBaseURL: server.URL,
		CoreBaseURL: server.URL,
	}, server.Client())

	_, err := svc.CreateSnapTransaction(context.Background(), &models.OrderRecord{
		OrderCode:      "SYM-SNAP-01",
		EventTitle:     "Simfoni",
		CategoryName:   "VIP",
		Quantity:       1,
		TotalPrice:     250000,
		UserName:       "Budi",
		UserEmail:      "budi@example.com",
		PaymentMethod:  "GOPAY",
		PaymentAccount: "081234567890",
	})
	if err != nil {
		t.Fatalf("CreateSnapTransaction gagal: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal([]byte(rawBody), &decoded); err != nil {
		t.Fatalf("Gagal parse payload: %v", err)
	}
	if _, exists := decoded["enabled_payments"]; exists {
		t.Fatalf("enabled_payments tidak boleh dikirim ke Midtrans, dapat %v", decoded["enabled_payments"])
	}
	if cust, ok := decoded["customer_details"].(map[string]interface{}); ok {
		if _, hasPhone := cust["phone"]; hasPhone {
			t.Fatalf("customer_details.phone tidak boleh dikirim, dapat %v", cust["phone"])
		}
	}
}

func TestMidtransService_VerifyNotificationSignature(t *testing.T) {
	svc := NewMidtransService(MidtransConfig{
		ServerKey:          "SB-Mid-server-primary",
		SignatureSecretKey: "Mid-sig-secret-real",
	}, nil)

	validSig := computeTestSignature("SYM-100001", "200", "500000.00", "Mid-sig-secret-real")
	notif := &MidtransNotification{
		OrderID:           "SYM-100001",
		StatusCode:        "200",
		GrossAmount:       "500000.00",
		TransactionStatus: "settlement",
		SignatureKey:      validSig,
	}

	if !svc.VerifyNotificationSignature(notif) {
		t.Error("Signature valid dengan raw gross_amount '500000.00' harus lulus")
	}

	reformattedSig := computeTestSignature("SYM-100001", "200", "500000", "Mid-sig-secret-real")
	notifBadAmount := *notif
	notifBadAmount.SignatureKey = reformattedSig
	if svc.VerifyNotificationSignature(&notifBadAmount) {
		t.Error("Signature yang dihitung tanpa '.00' terhadap gross_amount '500000.00' harus ditolak")
	}

	notifInvalid := *notif
	notifInvalid.SignatureKey = "invalid-signature"
	if svc.VerifyNotificationSignature(&notifInvalid) {
		t.Error("Signature tidak valid harus ditolak")
	}

	svcFallback := NewMidtransService(MidtransConfig{
		ServerKey:          "SB-Mid-server-fallback",
		SignatureSecretKey: "",
	}, nil)
	fallbackSig := computeTestSignature("SYM-100001", "200", "500000.00", "SB-Mid-server-fallback")
	notifFallback := *notif
	notifFallback.SignatureKey = fallbackSig
	if !svcFallback.VerifyNotificationSignature(&notifFallback) {
		t.Error("Fallback ke ServerKey saat SignatureSecretKey kosong harus lulus")
	}
}

func TestMidtransService_GetTransactionStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v2/SYM-PAID-01/status" {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status_code":        "200",
				"order_id":           "SYM-PAID-01",
				"gross_amount":       "500000.00",
				"transaction_id":     "tx-mid-999",
				"transaction_status": "settlement",
				"fraud_status":       "accept",
				"payment_type":       "bank_transfer",
				"va_numbers": []map[string]string{
					{"bank": "bca", "va_number": "1234567890"},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status_code":    "404",
			"status_message": "Transaction doesn't exist.",
		})
	}))
	defer server.Close()

	svc := NewMidtransService(MidtransConfig{
		ServerKey:   "SB-Mid-server-test-key",
		SnapBaseURL: server.URL,
		CoreBaseURL: server.URL,
	}, server.Client())

	status, err := svc.GetTransactionStatus(context.Background(), "SYM-PAID-01")
	if err != nil {
		t.Fatalf("GetTransactionStatus gagal: %v", err)
	}
	if status.TransactionStatus != "settlement" || status.PaymentType != "bank_transfer" || status.PrimaryBank() != "bca" {
		t.Errorf("Hasil status tidak sesuai: %+v", status)
	}

	_, err = svc.GetTransactionStatus(context.Background(), "SYM-NOT-STARTED")
	if !errors.Is(err, ErrMidtransTransactionNotFound) {
		t.Errorf("Status 404 harus mengembalikan ErrMidtransTransactionNotFound, dapat %v", err)
	}
}

func TestMidtransService_CancelAndExpireTransaction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost {
			t.Fatalf("Ekspektasi POST, dapat %s", r.Method)
		}
		switch r.URL.Path {
		case "/v2/SYM-CANCEL-OK/cancel", "/v2/SYM-EXPIRE-OK/expire":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status_code":        "200",
				"transaction_status": "cancel",
			})
		case "/v2/SYM-ALREADY-TERM/cancel":
			w.WriteHeader(http.StatusPreconditionFailed)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status_code":    "412",
				"status_message": "Merchant cannot modify the status of the transaction",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status_code":    "404",
				"status_message": "Transaction doesn't exist.",
			})
		}
	}))
	defer server.Close()

	svc := NewMidtransService(MidtransConfig{
		ServerKey:   "SB-Mid-server-test-key",
		SnapBaseURL: server.URL,
		CoreBaseURL: server.URL,
	}, server.Client())

	if err := svc.CancelTransaction(context.Background(), "SYM-CANCEL-OK"); err != nil {
		t.Fatalf("CancelTransaction gagal: %v", err)
	}
	if err := svc.ExpireTransaction(context.Background(), "SYM-EXPIRE-OK"); err != nil {
		t.Fatalf("ExpireTransaction gagal: %v", err)
	}
	if err := svc.CancelTransaction(context.Background(), "SYM-ALREADY-TERM"); err != nil {
		t.Fatalf("HTTP 412 harus diabaikan dengan aman saat transaksi sudah terminal, dapat: %v", err)
	}
	if err := svc.CancelTransaction(context.Background(), "SYM-MISSING"); !errors.Is(err, ErrMidtransTransactionNotFound) {
		t.Fatalf("Ekspektasi ErrMidtransTransactionNotFound untuk 404, dapat: %v", err)
	}
}
