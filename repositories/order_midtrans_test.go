package repositories

import (
	"context"
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/services"
)

func TestResolveMidtransTransition(t *testing.T) {
	cases := []struct {
		name            string
		currentStatus   string
		txStatus        string
		fraudStatus     string
		wantTarget      string
		wantPayStatus   string
		wantShouldApply bool
		wantJustIssued  bool
	}{
		{
			name:            "PENDING_PAYMENT menjadi ISSUED saat settlement",
			currentStatus:   "PENDING_PAYMENT",
			txStatus:        "settlement",
			fraudStatus:     "accept",
			wantTarget:      "ISSUED",
			wantPayStatus:   "settlement",
			wantShouldApply: true,
			wantJustIssued:  true,
		},
		{
			name:            "PENDING_PAYMENT menjadi ISSUED saat capture accept",
			currentStatus:   "PENDING_PAYMENT",
			txStatus:        "capture",
			fraudStatus:     "accept",
			wantTarget:      "ISSUED",
			wantPayStatus:   "capture",
			wantShouldApply: true,
			wantJustIssued:  true,
		},
		{
			name:            "PENDING_PAYMENT tetap PENDING_PAYMENT saat capture challenge",
			currentStatus:   "PENDING_PAYMENT",
			txStatus:        "capture",
			fraudStatus:     "challenge",
			wantTarget:      "PENDING_PAYMENT",
			wantPayStatus:   "challenge",
			wantShouldApply: true,
			wantJustIssued:  false,
		},
		{
			name:            "PENDING_PAYMENT menjadi EXPIRED saat expire",
			currentStatus:   "PENDING_PAYMENT",
			txStatus:        "expire",
			fraudStatus:     "",
			wantTarget:      "EXPIRED",
			wantPayStatus:   "expire",
			wantShouldApply: true,
			wantJustIssued:  false,
		},
		{
			name:            "PENDING_PAYMENT menjadi CANCELLED saat cancel",
			currentStatus:   "PENDING_PAYMENT",
			txStatus:        "cancel",
			fraudStatus:     "",
			wantTarget:      "CANCELLED",
			wantPayStatus:   "cancel",
			wantShouldApply: true,
			wantJustIssued:  false,
		},
		{
			name:            "PENDING_PAYMENT menjadi CANCELLED saat deny",
			currentStatus:   "PENDING_PAYMENT",
			txStatus:        "deny",
			fraudStatus:     "",
			wantTarget:      "CANCELLED",
			wantPayStatus:   "deny",
			wantShouldApply: true,
			wantJustIssued:  false,
		},
		{
			name:            "Idempotency: ISSUED + settlement duplikat diabaikan",
			currentStatus:   "ISSUED",
			txStatus:        "settlement",
			fraudStatus:     "accept",
			wantTarget:      "ISSUED",
			wantPayStatus:   "settlement",
			wantShouldApply: false,
			wantJustIssued:  false,
		},
		{
			name:            "Monotonicity: ISSUED tidak boleh ditimpa expire terlambat",
			currentStatus:   "ISSUED",
			txStatus:        "expire",
			fraudStatus:     "",
			wantTarget:      "ISSUED",
			wantPayStatus:   "expire",
			wantShouldApply: false,
			wantJustIssued:  false,
		},
		{
			name:            "Monotonicity: CHECKED_IN tidak boleh ditimpa cancel terlambat",
			currentStatus:   "CHECKED_IN",
			txStatus:        "cancel",
			fraudStatus:     "",
			wantTarget:      "CHECKED_IN",
			wantPayStatus:   "cancel",
			wantShouldApply: false,
			wantJustIssued:  false,
		},
		{
			name:            "Monotonicity: REFUNDED tidak boleh ditimpa settlement",
			currentStatus:   "REFUNDED",
			txStatus:        "settlement",
			fraudStatus:     "accept",
			wantTarget:      "REFUNDED",
			wantPayStatus:   "settlement",
			wantShouldApply: false,
			wantJustIssued:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target, payStatus, shouldApply, justIssued := resolveMidtransTransition(tc.currentStatus, tc.txStatus, tc.fraudStatus)
			if target != tc.wantTarget {
				t.Errorf("target = %q, ekspektasi %q", target, tc.wantTarget)
			}
			if payStatus != tc.wantPayStatus {
				t.Errorf("payStatus = %q, ekspektasi %q", payStatus, tc.wantPayStatus)
			}
			if shouldApply != tc.wantShouldApply {
				t.Errorf("shouldApply = %v, ekspektasi %v", shouldApply, tc.wantShouldApply)
			}
			if justIssued != tc.wantJustIssued {
				t.Errorf("justIssued = %v, ekspektasi %v", justIssued, tc.wantJustIssued)
			}
		})
	}
}

func TestOrderRepository_FailPendingOrderReleasesInventoryAndPromo(t *testing.T) {
	ctx := context.Background()
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			return stubQueryResult{
				columns: []string{"status", "event_id", "category_name", "quantity", "promo_code"},
				rows:    [][]driver.Value{{"PENDING_PAYMENT", "evt-1", "VIP Pit", int64(2), "SIMFONI20"}},
			}
		},
	}

	repo := NewOrderRepository(newStubDB(t, state))
	if err := repo.FailPendingOrder(ctx, "ord-pending-1"); err != nil {
		t.Fatalf("FailPendingOrder gagal: %v", err)
	}

	var releasedQuota, releasedSeats, restoredPromo, deletedPromoUsage bool
	for _, c := range state.calls {
		if strings.Contains(c.query, "UPDATE ticket_categories") && strings.Contains(c.query, "remaining_quota + $1") {
			releasedQuota = true
		}
		if strings.Contains(c.query, "UPDATE seats") && strings.Contains(c.query, "status = 'AVAILABLE'") {
			releasedSeats = true
		}
		if strings.Contains(c.query, "UPDATE promotions") && strings.Contains(c.query, "remaining_quota + 1") {
			restoredPromo = true
		}
		if strings.Contains(c.query, "DELETE FROM user_promo_usages") {
			deletedPromoUsage = true
		}
	}
	if !releasedQuota || !releasedSeats || !restoredPromo || !deletedPromoUsage {
		t.Fatalf("Kompensasi inventori/promo belum lengkap: quota=%v seats=%v promo=%v usage=%v", releasedQuota, releasedSeats, restoredPromo, deletedPromoUsage)
	}
}

func TestOrderRepository_ProcessMidtransPaymentUpdate_SettlementAndExpire(t *testing.T) {
	ctx := context.Background()

	t.Run("Settlement mengubah PENDING_PAYMENT ke ISSUED dan menyimpan default refund e-wallet", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				if strings.Contains(query, "FOR UPDATE") && strings.Contains(query, "FROM orders") {
					return stubQueryResult{
						columns: []string{
							"id", "status", "event_id", "category_name", "quantity", "promo_code",
							"user_id", "payment_method", "payment_account", "payment_account_holder",
						},
						rows: [][]driver.Value{{
							"ord-mid-1", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(2), "",
							"usr-1", "GOPAY", "081234567890", "Budi",
						}},
					}
				}
				return stubQueryResult{
					columns: orderStubColumns(),
					rows:    [][]driver.Value{sampleOrderRow("ISSUED")},
				}
			},
		}

		repo := NewOrderRepository(newStubDB(t, state))
		updated, justIssued, err := repo.ProcessMidtransPaymentUpdate(ctx, &services.MidtransNotification{
			OrderID:           "SYM-100001",
			TransactionID:     "tx-mid-123",
			TransactionStatus: "settlement",
			FraudStatus:       "accept",
			PaymentType:       "gopay",
		})
		if err != nil {
			t.Fatalf("ProcessMidtransPaymentUpdate gagal: %v", err)
		}
		if !justIssued {
			t.Fatal("Ekspektasi justIssued = true saat pertama kali settlement")
		}
		if updated == nil || updated.Status != "ISSUED" {
			t.Fatalf("Ekspektasi order ISSUED, dapat %+v", updated)
		}

		var savedDefaultRefund bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE users") && strings.Contains(c.query, "default_refund_bank") {
				savedDefaultRefund = true
			}
		}
		if !savedDefaultRefund {
			t.Fatal("Default refund e-wallet member wajib disimpan saat pembayaran terkonfirmasi ISSUED")
		}
	})

	t.Run("Expire melepaskan kursi, kuota tiket, dan promo", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				if strings.Contains(query, "FOR UPDATE") && strings.Contains(query, "FROM orders") {
					return stubQueryResult{
						columns: []string{
							"id", "status", "event_id", "category_name", "quantity", "promo_code",
							"user_id", "payment_method", "payment_account", "payment_account_holder",
						},
						rows: [][]driver.Value{{
							"ord-mid-2", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), "PROMO10",
							"usr-1", "BCA_VA", "", "Budi",
						}},
					}
				}
				return stubQueryResult{
					columns: orderStubColumns(),
					rows:    [][]driver.Value{sampleOrderRow("EXPIRED")},
				}
			},
		}

		repo := NewOrderRepository(newStubDB(t, state))
		updated, justIssued, err := repo.ProcessMidtransPaymentUpdate(ctx, &services.MidtransNotification{
			OrderID:           "SYM-100002",
			TransactionID:     "tx-mid-456",
			TransactionStatus: "expire",
			PaymentType:       "bank_transfer",
		})
		if err != nil {
			t.Fatalf("ProcessMidtransPaymentUpdate expire gagal: %v", err)
		}
		if justIssued {
			t.Fatal("Expire tidak boleh menandai justIssued = true")
		}
		if updated == nil || updated.Status != "EXPIRED" {
			t.Fatalf("Ekspektasi order EXPIRED, dapat %+v", updated)
		}

		var restoredSeats, restoredPromo bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE seats") && strings.Contains(c.query, "status = 'AVAILABLE'") {
				restoredSeats = true
			}
			if strings.Contains(c.query, "UPDATE promotions") && strings.Contains(c.query, "remaining_quota + 1") {
				restoredPromo = true
			}
		}
		if !restoredSeats || !restoredPromo {
			t.Fatalf("Expire wajib melepaskan kursi dan kuota promo: seats=%v promo=%v", restoredSeats, restoredPromo)
		}
	})
}

func TestOrderRepository_ExpireStalePendingOrders(t *testing.T) {
	ctx := context.Background()
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			return stubQueryResult{
				columns: []string{"id", "event_id", "category_name", "quantity", "promo_code"},
				rows:    [][]driver.Value{{"ord-stale-1", "evt-1", "VIP Pit", int64(2), "EARLYBIRD"}},
			}
		},
	}

	repo := NewOrderRepository(newStubDB(t, state))
	expiredCount, err := repo.ExpireStalePendingOrders(ctx, time.Minute)
	if err != nil {
		t.Fatalf("ExpireStalePendingOrders gagal: %v", err)
	}
	if expiredCount != 1 {
		t.Fatalf("Ekspektasi expiredCount = 1, dapat %d", expiredCount)
	}
}

func TestValidateAdminOrderStatusTransition(t *testing.T) {
	cases := []struct {
		name        string
		current     string
		target      string
		expectError bool
	}{
		{"Menolak EXPIRED kembali ke ISSUED", "EXPIRED", "ISSUED", true},
		{"Menolak CANCELLED kembali ke ISSUED", "CANCELLED", "ISSUED", true},
		{"Menolak FAILED kembali ke ISSUED", "FAILED", "ISSUED", true},
		{"Menolak REFUNDED kembali ke ISSUED", "REFUNDED", "ISSUED", true},
		{"Menolak PENDING_PAYMENT dipaksa manual ke ISSUED", "PENDING_PAYMENT", "ISSUED", true},
		{"Menolak PENDING_PAYMENT dipaksa manual ke CHECKED_IN", "PENDING_PAYMENT", "CHECKED_IN", true},
		{"Mengizinkan PENDING_PAYMENT dibatalkan ke CANCELLED", "PENDING_PAYMENT", "CANCELLED", false},
		{"Mengizinkan ISSUED ke VERIFIED", "ISSUED", "VERIFIED", false},
		{"Mengizinkan ISSUED ke REMINDED", "ISSUED", "REMINDED", false},
		{"Mengizinkan ISSUED ke CHECKED_IN", "ISSUED", "CHECKED_IN", false},
		{"Mengizinkan ISSUED ke CANCELLED", "ISSUED", "CANCELLED", false},
		{"Mengizinkan ISSUED ke REFUNDED", "ISSUED", "REFUNDED", false},
		{"Mengizinkan CANCELLED ke REFUNDED", "CANCELLED", "REFUNDED", false},
		{"Mengizinkan status sama (no-op)", "EXPIRED", "EXPIRED", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAdminOrderStatusTransition(tc.current, tc.target)
			if tc.expectError && err == nil {
				t.Errorf("validateAdminOrderStatusTransition(%q, %q) ekspektasi error, dapat nil", tc.current, tc.target)
			}
			if !tc.expectError && err != nil {
				t.Errorf("validateAdminOrderStatusTransition(%q, %q) ekspektasi nil, dapat %v", tc.current, tc.target, err)
			}
		})
	}
}
