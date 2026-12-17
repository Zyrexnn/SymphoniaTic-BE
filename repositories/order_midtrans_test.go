package repositories

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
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
			name:            "CANCELLED + settlement ditandai PAID_AFTER_CANCEL",
			currentStatus:   "CANCELLED",
			txStatus:        "settlement",
			fraudStatus:     "accept",
			wantTarget:      "PAID_AFTER_CANCEL",
			wantPayStatus:   "settlement",
			wantShouldApply: true,
			wantJustIssued:  false,
		},
		{
			name:            "EXPIRED + capture accept ditandai PAID_AFTER_CANCEL",
			currentStatus:   "EXPIRED",
			txStatus:        "capture",
			fraudStatus:     "accept",
			wantTarget:      "PAID_AFTER_CANCEL",
			wantPayStatus:   "capture",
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

func TestProcessMidtransPaymentUpdate_ClearsStaleEWalletAccount(t *testing.T) {
	ctx := context.Background()

	t.Run("Pembayaran berubah dari GOPAY ke BRI_VA mengosongkan payment_account", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				if strings.Contains(query, "FOR UPDATE") && strings.Contains(query, "FROM orders") {
					return stubQueryResult{
						columns: []string{
							"id", "status", "event_id", "category_name", "quantity", "promo_code",
							"user_id", "payment_method", "payment_account", "payment_account_holder",
						},
						rows: [][]driver.Value{{
							"ord-stale-1", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), "",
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
		_, _, err := repo.ProcessMidtransPaymentUpdate(ctx, &services.MidtransNotification{
			OrderID:           "SYM-STALE-1",
			TransactionID:     "tx-bri-1",
			TransactionStatus: "settlement",
			FraudStatus:       "accept",
			PaymentType:       "bank_transfer",
			VANumbers:         []services.MidtransVANumber{{Bank: "bri", VANumber: "12345"}},
		})
		if err != nil {
			t.Fatalf("ProcessMidtransPaymentUpdate gagal: %v", err)
		}

		var foundUpdate bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE users") {
				t.Fatalf("tidak boleh menyimpan default_refund_* dari payment_account lama saat berganti e-wallet: %v", c.args)
			}
			if strings.Contains(c.query, "UPDATE orders") && strings.Contains(c.query, "payment_account = CASE WHEN") {
				foundUpdate = true
				if c.args[1] != "BRI_VA" {
					t.Fatalf("ekspektasi payment_method BRI_VA, dapat %v", c.args[1])
				}
				keepAccount, ok := c.args[7].(bool)
				if !ok || keepAccount {
					t.Fatalf("ekspektasi argumen keepAccount=false untuk BRI_VA, dapat %v", c.args)
				}
			}
		}
		if !foundUpdate {
			t.Fatal("UPDATE orders tidak menyertakan pembersihan kondisional payment_account")
		}
	})

	t.Run("Pembayaran tetap GOPAY mempertahankan payment_account", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				if strings.Contains(query, "FOR UPDATE") && strings.Contains(query, "FROM orders") {
					return stubQueryResult{
						columns: []string{
							"id", "status", "event_id", "category_name", "quantity", "promo_code",
							"user_id", "payment_method", "payment_account", "payment_account_holder",
						},
						rows: [][]driver.Value{{
							"ord-ew-1", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), "",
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
		_, _, err := repo.ProcessMidtransPaymentUpdate(ctx, &services.MidtransNotification{
			OrderID:           "SYM-EW-1",
			TransactionID:     "tx-gopay-1",
			TransactionStatus: "settlement",
			FraudStatus:       "accept",
			PaymentType:       "gopay",
		})
		if err != nil {
			t.Fatalf("ProcessMidtransPaymentUpdate gagal: %v", err)
		}

		var foundUpdate bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE orders") && strings.Contains(c.query, "payment_account = CASE WHEN") {
				foundUpdate = true
				if c.args[1] != "GOPAY" {
					t.Fatalf("ekspektasi payment_method GOPAY, dapat %v", c.args[1])
				}
				keepAccount, ok := c.args[7].(bool)
				if !ok || !keepAccount {
					t.Fatalf("ekspektasi argumen keepAccount=true untuk GOPAY, dapat %v", c.args)
				}
			}
		}
		if !foundUpdate {
			t.Fatal("UPDATE orders tidak menyertakan pembersihan kondisional payment_account")
		}
	})

	t.Run("Pembayaran berubah dari GOPAY ke SHOPEEPAY mengosongkan payment_account", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				if strings.Contains(query, "FOR UPDATE") && strings.Contains(query, "FROM orders") {
					return stubQueryResult{
						columns: []string{
							"id", "status", "event_id", "category_name", "quantity", "promo_code",
							"user_id", "payment_method", "payment_account", "payment_account_holder",
						},
						rows: [][]driver.Value{{
							"ord-ew-2", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), "",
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
		_, _, err := repo.ProcessMidtransPaymentUpdate(ctx, &services.MidtransNotification{
			OrderID:           "SYM-EW-2",
			TransactionID:     "tx-spay-1",
			TransactionStatus: "settlement",
			FraudStatus:       "accept",
			PaymentType:       "shopeepay",
		})
		if err != nil {
			t.Fatalf("ProcessMidtransPaymentUpdate gagal: %v", err)
		}

		var foundUpdate bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE users") {
				t.Fatalf("tidak boleh menyimpan default_refund_* dari payment_account lama saat berganti e-wallet: %v", c.args)
			}
			if strings.Contains(c.query, "UPDATE orders") && strings.Contains(c.query, "payment_account = CASE WHEN") {
				foundUpdate = true
				if c.args[1] != "SHOPEEPAY" {
					t.Fatalf("ekspektasi payment_method SHOPEEPAY, dapat %v", c.args[1])
				}
				keepAccount, ok := c.args[7].(bool)
				if !ok || keepAccount {
					t.Fatalf("ekspektasi argumen keepAccount=false saat berganti e-wallet, dapat %v", c.args)
				}
			}
		}
		if !foundUpdate {
			t.Fatal("UPDATE orders tidak menyertakan pembersihan kondisional payment_account")
		}
	})
}

func TestOrderRepository_ExpireStalePendingOrders(t *testing.T) {
	ctx := context.Background()
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			return stubQueryResult{
				columns: []string{"id", "order_code", "event_id", "category_name", "quantity", "promo_code"},
				rows:    [][]driver.Value{{"ord-stale-1", "SYM-STALE1", "evt-1", "VIP Pit", int64(2), "EARLYBIRD"}},
			}
		},
	}

	repo := NewOrderRepository(newStubDB(t, state))
	expiredCodes, err := repo.ExpireStalePendingOrderCodes(ctx, time.Minute)
	if err != nil {
		t.Fatalf("ExpireStalePendingOrderCodes gagal: %v", err)
	}
	if len(expiredCodes) != 1 || expiredCodes[0] != "SYM-STALE1" {
		t.Fatalf("Ekspektasi expiredCodes = [SYM-STALE1], dapat %v", expiredCodes)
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

func TestOrderRepository_CancelPendingOrderAndRevertCheckIn(t *testing.T) {
	ctx := context.Background()

	t.Run("CancelPendingOrder melepaskan kursi, kuota tiket, dan kuota promo", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				if strings.Contains(query, "FOR UPDATE") {
					return stubQueryResult{
						columns: []string{"id", "status", "event_id", "category_name", "quantity", "promo_code", "user_id", "user_email"},
						rows:    [][]driver.Value{{"ord-can-1", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(2), "EARLYBIRD", "", "guest@example.com"}},
					}
				}
				return stubQueryResult{
					columns: orderStubColumns(),
					rows:    [][]driver.Value{sampleOrderRow("CANCELLED")},
				}
			},
		}

		repo := NewOrderRepository(newStubDB(t, state))
		updated, err := repo.CancelPendingOrder(ctx, "SYM-CAN1", "", "guest@example.com")
		if err != nil {
			t.Fatalf("CancelPendingOrder gagal: %v", err)
		}
		if updated == nil || updated.Status != "CANCELLED" {
			t.Fatalf("Status ekspektasi CANCELLED, dapat: %+v", updated)
		}

		var releasedSeats, releasedPromo bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE seats") && strings.Contains(c.query, "AVAILABLE") {
				releasedSeats = true
			}
			if strings.Contains(c.query, "UPDATE promotions") && strings.Contains(c.query, "LEAST(quota") {
				releasedPromo = true
			}
		}
		if !releasedSeats || !releasedPromo {
			t.Fatalf("Pembatalan wajib melepas kursi dan promo: seats=%v promo=%v", releasedSeats, releasedPromo)
		}
	})

	t.Run("CancelPendingOrder menolak email tidak cocok dan status bukan PENDING_PAYMENT", func(t *testing.T) {
		stateWrongEmail := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				return stubQueryResult{
					columns: []string{"id", "status", "event_id", "category_name", "quantity", "promo_code", "user_id", "user_email"},
					rows:    [][]driver.Value{{"ord-can-2", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), "", "", "owner@example.com"}},
				}
			},
		}
		repo1 := NewOrderRepository(newStubDB(t, stateWrongEmail))
		if _, err := repo1.CancelPendingOrder(ctx, "SYM-CAN2", "", "other@example.com"); !errors.Is(err, ErrOrderNotOwned) {
			t.Fatalf("Ekspektasi ErrOrderNotOwned, dapat %v", err)
		}

		statePaid := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				return stubQueryResult{
					columns: []string{"id", "status", "event_id", "category_name", "quantity", "promo_code", "user_id", "user_email"},
					rows:    [][]driver.Value{{"ord-can-3", "ISSUED", "evt-1", "VIP Pit", int64(1), "", "", "owner@example.com"}},
				}
			},
		}
		repo2 := NewOrderRepository(newStubDB(t, statePaid))
		if _, err := repo2.CancelPendingOrder(ctx, "SYM-CAN3", "", "owner@example.com"); !errors.Is(err, ErrOrderCannotBeCancelled) {
			t.Fatalf("Ekspektasi ErrOrderCannotBeCancelled, dapat %v", err)
		}

		// Guest tidak boleh membatalkan pesanan milik akun terdaftar hanya dengan menebak email
		stateMemberOrder := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				return stubQueryResult{
					columns: []string{"id", "status", "event_id", "category_name", "quantity", "promo_code", "user_id", "user_email"},
					rows:    [][]driver.Value{{"ord-can-4", "PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), "", "usr-member-99", "member@example.com"}},
				}
			},
		}
		repo3 := NewOrderRepository(newStubDB(t, stateMemberOrder))
		if _, err := repo3.CancelPendingOrder(ctx, "SYM-CAN4", "", "member@example.com"); !errors.Is(err, ErrOrderNotOwned) {
			t.Fatalf("Guest harus ditolak membatalkan order milik akun terdaftar, dapat %v", err)
		}
	})
}

func TestRefundRepository_PromoRollbackAndWithdraw(t *testing.T) {
	ctx := context.Background()

	t.Run("UpdateRefundStatus APPROVED mengembalikan kuota promo dan menghapus pemakaian promo", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				return stubQueryResult{
					columns: []string{"order_id", "order_code", "user_email", "refund_amount", "status", "event_id", "category_name", "quantity", "promo_code"},
					rows:    [][]driver.Value{{"ord-ref-1", "SYM-REF1", "buyer@example.com", float64(450000), "PENDING", "evt-1", "VIP Pit", int64(1), "SYMPHONIA10"}},
				}
			},
		}
		repo := NewRefundRepository(newStubDB(t, state))
		updated, err := repo.UpdateRefundStatus(ctx, "rf-1", "APPROVED", "Disetujui")
		if err != nil {
			t.Fatalf("UpdateRefundStatus gagal: %v", err)
		}
		if updated.Status != "APPROVED" {
			t.Fatalf("Ekspektasi APPROVED, dapat %s", updated.Status)
		}

		var restoredPromo, deletedUsage bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE promotions") && strings.Contains(c.query, "remaining_quota") {
				restoredPromo = true
			}
			if strings.Contains(c.query, "DELETE FROM user_promo_usages") {
				deletedUsage = true
			}
		}
		if !restoredPromo || !deletedUsage {
			t.Fatalf("Refund APPROVED wajib mengembalikan kuota & hapus usage promo: promo=%v usage=%v", restoredPromo, deletedUsage)
		}
	})

	t.Run("WithdrawRefund mengembalikan order ke ISSUED", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				return stubQueryResult{
					columns: []string{"id", "order_id", "order_code", "user_email", "refund_amount", "status", "user_id", "user_email", "order_status"},
					rows:    [][]driver.Value{{"rf-w-1", "ord-w-1", "SYM-W1", "buyer@example.com", float64(450000), "PENDING", "usr-1", "buyer@example.com", "REFUND_REQUESTED"}},
				}
			},
		}
		repo := NewRefundRepository(newStubDB(t, state))
		res, err := repo.WithdrawRefund(ctx, "SYM-W1", "usr-1", "buyer@example.com")
		if err != nil {
			t.Fatalf("WithdrawRefund gagal: %v", err)
		}
		if res.Status != "WITHDRAWN" {
			t.Fatalf("Ekspektasi WITHDRAWN, dapat %s", res.Status)
		}
	})

	t.Run("UpdateRefundStatus menolak memproses ulang refund berstatus WITHDRAWN", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				return stubQueryResult{
					columns: []string{"order_id", "order_code", "user_email", "refund_amount", "status", "event_id", "category_name", "quantity", "promo_code"},
					rows:    [][]driver.Value{{"ord-ref-2", "SYM-REF2", "buyer@example.com", float64(450000), "WITHDRAWN", "evt-1", "VIP Pit", int64(1), ""}},
				}
			},
		}
		repo := NewRefundRepository(newStubDB(t, state))
		if _, err := repo.UpdateRefundStatus(ctx, "rf-2", "APPROVED", "Stale approve"); !errors.Is(err, ErrInvalidOrderStatusTransition) {
			t.Fatalf("Ekspektasi ErrInvalidOrderStatusTransition untuk refund WITHDRAWN, dapat %v", err)
		}
	})
}

func TestValidateAdminOrderStatusTransition_RefundRequestedToRefundedRejected(t *testing.T) {
	err := validateAdminOrderStatusTransition("REFUND_REQUESTED", "REFUNDED")
	if !errors.Is(err, ErrInvalidOrderStatusTransition) {
		t.Fatalf("ekspektasi ErrInvalidOrderStatusTransition, dapat %v", err)
	}
	if err := validateAdminOrderStatusTransition("ISSUED", "CANCELLED"); err != nil {
		t.Fatalf("ISSUED ke CANCELLED harus boleh, dapat %v", err)
	}
}

func TestDefaultPaymentExpiry(t *testing.T) {
	t.Setenv("MIDTRANS_EXPIRY_MINUTES", "")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	if got := defaultPaymentExpiry(now); !got.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("default 15 menit, dapat %v", got)
	}
	t.Setenv("MIDTRANS_EXPIRY_MINUTES", "30")
	if got := defaultPaymentExpiry(now); !got.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("kustom 30 menit, dapat %v", got)
	}
}

func TestReleaseCategoryQuotaPrefersCategoryID(t *testing.T) {
	ctx := context.Background()
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			if strings.Contains(query, "SELECT status, event_id, category_name, quantity") {
				return stubQueryResult{
					columns: []string{"status", "event_id", "category_name", "quantity", "promo_code"},
					rows:    [][]driver.Value{{"PENDING_PAYMENT", "evt-1", "VIP Pit", int64(1), ""}},
				}
			}
			if strings.Contains(query, "SELECT COALESCE(category_id, '') FROM orders") {
				return stubQueryResult{columns: []string{"category_id"}, rows: [][]driver.Value{{"cat-vip-1"}}}
			}
			return stubQueryResult{}
		},
	}
	repo := NewOrderRepository(newStubDB(t, state))
	if err := repo.FailPendingOrder(ctx, "ord-cat-1"); err != nil {
		t.Fatalf("FailPendingOrder gagal: %v", err)
	}
	found := false
	for _, c := range state.calls {
		if strings.Contains(c.query, "UPDATE ticket_categories") && strings.Contains(c.query, "WHERE id = $2") {
			found = true
		}
	}
	if !found {
		t.Fatal("ekspektasi pelepasan kuota memakai category_id (WHERE id = $2)")
	}
}

func TestOrderRepository_CreateOrderTakesPurchaseAdvisoryLock(t *testing.T) {
	ctx := context.Background()
	futureConcert := time.Now().Add(48 * time.Hour)
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			switch {
			case strings.Contains(query, "FROM events"):
				return stubQueryResult{
					columns: []string{"title", "artist", "venue", "date", "time", "open_gate", "address", "is_closed", "status", "event_date_time", "sales_end_at"},
					rows:    [][]driver.Value{{"Simfoni", "Orkestra", "Aula", "2027-04-18", "19:30", "18:00", "Jl", false, "SCHEDULED", futureConcert, nil}},
				}
			case strings.Contains(query, "SUM(quantity)") && strings.Contains(query, "FROM orders"):
				return stubQueryResult{columns: []string{"existing_qty"}, rows: [][]driver.Value{{int64(0)}}}
			case strings.Contains(query, "FROM ticket_categories"):
				return stubQueryResult{
					columns: []string{"id", "event_id", "name", "price", "quota", "remaining_quota"},
					rows:    [][]driver.Value{{"cat-vip", "evt-1", "VIP Pit", float64(750000), int64(14), int64(14)}},
				}
			default:
				return stubQueryResult{}
			}
		},
	}
	rec, _ := NewOrderRepository(newStubDB(t, state)).CreateOrder(ctx, &models.CreateOrderRequest{
		EventID: "evt-1", TicketCategoryID: "cat-vip", Quantity: 1, UserName: "Budi", UserEmail: "budi@example.com",
	}, "usr-1")
	locked := false
	for _, c := range state.calls {
		if strings.Contains(c.query, "pg_advisory_xact_lock") {
			locked = true
		}
	}
	if !locked {
		t.Fatal("ekspektasi CreateOrder mengambil pg_advisory_xact_lock")
	}
	if rec == nil || rec.PaymentExpiredAt == nil {
		t.Fatalf("ekspektasi PaymentExpiredAt terisi pada CreateOrder PENDING_PAYMENT, dapat %+v", rec)
	}
}

func TestOrderRepository_CreateOrder_PaymentMethodBySnapOrFree(t *testing.T) {
	ctx := context.Background()
	futureConcert := time.Now().Add(48 * time.Hour)

	t.Run("Total > 0 menghasilkan MIDTRANS_SNAP dengan payment_account kosong walau klien mengirim GOPAY", func(t *testing.T) {
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				switch {
				case strings.Contains(query, "FROM events"):
					return stubQueryResult{
						columns: []string{"title", "artist", "venue", "date", "time", "open_gate", "address", "is_closed", "status", "event_date_time", "sales_end_at"},
						rows:    [][]driver.Value{{"Simfoni", "Orkestra", "Aula", "2027-04-18", "19:30", "18:00", "Jl", false, "SCHEDULED", futureConcert, nil}},
					}
				case strings.Contains(query, "SUM(quantity)") && strings.Contains(query, "FROM orders"):
					return stubQueryResult{columns: []string{"existing_qty"}, rows: [][]driver.Value{{int64(0)}}}
				case strings.Contains(query, "FROM ticket_categories"):
					return stubQueryResult{
						columns: []string{"id", "event_id", "name", "price", "quota", "remaining_quota"},
						rows:    [][]driver.Value{{"cat-vip", "evt-1", "VIP Pit", float64(750000), int64(14), int64(14)}},
					}
				default:
					return stubQueryResult{}
				}
			},
		}
		rec, err := NewOrderRepository(newStubDB(t, state)).CreateOrder(ctx, &models.CreateOrderRequest{
			EventID:          "evt-1",
			TicketCategoryID: "cat-vip",
			Quantity:         1,
			UserName:         "Budi",
			UserEmail:        "budi@example.com",
			PaymentMethod:    "GOPAY",
			PaymentAccount:   "081234567890",
		}, "usr-1")
		if err != nil {
			t.Fatalf("CreateOrder gagal: %v", err)
		}
		if rec.PaymentMethod != models.PaymentMethodMidtransSnap {
			t.Fatalf("ekspektasi PaymentMethod %q, dapat %q", models.PaymentMethodMidtransSnap, rec.PaymentMethod)
		}
		if rec.PaymentAccount != "" {
			t.Fatalf("ekspektasi PaymentAccount kosong, dapat %q", rec.PaymentAccount)
		}
		var foundInsert bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "INSERT INTO orders") {
				foundInsert = true
				if len(c.args) < 22 || c.args[20] != models.PaymentMethodMidtransSnap || c.args[21] != "" {
					t.Fatalf("ekspektasi argumen INSERT payment_method=%q payment_account=\"\", dapat %v", models.PaymentMethodMidtransSnap, c.args)
				}
			}
		}
		if !foundInsert {
			t.Fatal("INSERT INTO orders tidak dijalankan")
		}
	})

	t.Run("Total == 0 (promo 100%) menghasilkan FREE dan status ISSUED", func(t *testing.T) {
		now := time.Now()
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				switch {
				case strings.Contains(query, "FROM events"):
					return stubQueryResult{
						columns: []string{"title", "artist", "venue", "date", "time", "open_gate", "address", "is_closed", "status", "event_date_time", "sales_end_at"},
						rows:    [][]driver.Value{{"Simfoni", "Orkestra", "Aula", "2027-04-18", "19:30", "18:00", "Jl", false, "SCHEDULED", futureConcert, nil}},
					}
				case strings.Contains(query, "SUM(quantity)") && strings.Contains(query, "FROM orders"):
					return stubQueryResult{columns: []string{"existing_qty"}, rows: [][]driver.Value{{int64(0)}}}
				case strings.Contains(query, "FROM ticket_categories"):
					return stubQueryResult{
						columns: []string{"id", "event_id", "name", "price", "quota", "remaining_quota"},
						rows:    [][]driver.Value{{"cat-vip", "evt-1", "VIP Pit", float64(500000), int64(14), int64(14)}},
					}
				case strings.Contains(query, "FROM promotions"):
					return stubQueryResult{
						columns: []string{"id", "code", "discount_type", "discount_value", "min_order_amount", "max_discount_amount", "is_member_only", "is_active", "remaining_quota", "valid_from", "valid_until"},
						rows:    [][]driver.Value{{"promo-100", "GRATIS100", "PERCENTAGE", float64(100), float64(0), float64(0), false, true, int64(5), now.Add(-time.Hour), now.Add(time.Hour)}},
					}
				case strings.Contains(query, "FROM user_promo_usages"):
					return stubQueryResult{columns: []string{"exists"}, rows: [][]driver.Value{{false}}}
				default:
					return stubQueryResult{}
				}
			},
		}
		rec, err := NewOrderRepository(newStubDB(t, state)).CreateOrder(ctx, &models.CreateOrderRequest{
			EventID:          "evt-1",
			TicketCategoryID: "cat-vip",
			Quantity:         1,
			UserName:         "Budi",
			UserEmail:        "budi@example.com",
			PromoCode:        "GRATIS100",
			PaymentMethod:    "BCA_VA",
		}, "usr-1")
		if err != nil {
			t.Fatalf("CreateOrder promo 100%% gagal: %v", err)
		}
		if rec.Status != "ISSUED" || rec.PaymentMethod != models.PaymentMethodFree {
			t.Fatalf("ekspektasi status ISSUED & PaymentMethod %q, dapat status=%q method=%q", models.PaymentMethodFree, rec.Status, rec.PaymentMethod)
		}
	})
}

func TestValidateAdminOrderStatusTransition_RefundRequestedAndLatePayment(t *testing.T) {
	cases := []struct {
		name    string
		current string
		target  string
		wantErr bool
	}{
		{"REFUND_REQUESTED ke REFUNDED ditolak", "REFUND_REQUESTED", "REFUNDED", true},
		{"REFUND_REQUESTED ke ISSUED ditolak", "REFUND_REQUESTED", "ISSUED", true},
		{"REFUND_REQUESTED ke CANCELLED ditolak", "REFUND_REQUESTED", "CANCELLED", true},
		{"REFUND_REQUESTED ke VERIFIED ditolak", "REFUND_REQUESTED", "VERIFIED", true},
		{"PAID_AFTER_CANCEL ke ISSUED ditolak", "PAID_AFTER_CANCEL", "ISSUED", true},
		{"PAID_AFTER_CANCEL ke REFUNDED boleh", "PAID_AFTER_CANCEL", "REFUNDED", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAdminOrderStatusTransition(tc.current, tc.target)
			if tc.wantErr && !errors.Is(err, ErrInvalidOrderStatusTransition) {
				t.Fatalf("ekspektasi ErrInvalidOrderStatusTransition, dapat %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ekspektasi nil, dapat %v", err)
			}
		})
	}
}


func TestSubmitDirectUserRefund_SaveAsDefaultFalse(t *testing.T) {
	ctx := context.Background()
	runCase := func(t *testing.T, saveFlag *bool, wantUserUpdate bool) {
		t.Helper()
		state := &stubDBState{
			queryRouter: func(query string, args []driver.Value) stubQueryResult {
				switch {
				case strings.Contains(query, "FROM orders"):
					return stubQueryResult{
						columns: []string{"status", "checked_in_seats"},
						rows:    [][]driver.Value{{"ISSUED", ""}},
					}
				case strings.Contains(query, "FROM refund_requests"):
					return stubQueryResult{columns: []string{"id", "status"}}
				default:
					return stubQueryResult{}
				}
			},
		}
		repo := NewRefundRepository(newStubDB(t, state))
		_, err := repo.SubmitDirectUserRefund(ctx, &models.OrderRecord{
			ID: "ord-1", OrderCode: "SYM-1", UserID: "usr-1", UserEmail: "a@b.com", TotalPrice: 100000,
		}, &models.SubmitUserRefundInput{
			BankName:      "GoPay",
			AccountNumber: "081234567890",
			AccountHolder: "Budi",
			SaveAsDefault: saveFlag,
		})
		if err != nil {
			t.Fatalf("SubmitDirectUserRefund gagal: %v", err)
		}
		var updatedUsers bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE users") && strings.Contains(c.query, "default_refund_bank") {
				updatedUsers = true
			}
		}
		if updatedUsers != wantUserUpdate {
			t.Fatalf("ekspektasi UPDATE users=%v, dapat %v", wantUserUpdate, updatedUsers)
		}
	}

	f := false
	tr := true
	t.Run("SaveAsDefault false tidak memperbarui default_refund_*", func(t *testing.T) { runCase(t, &f, false) })
	t.Run("SaveAsDefault nil memperbarui default_refund_*", func(t *testing.T) { runCase(t, nil, true) })
	t.Run("SaveAsDefault true memperbarui default_refund_*", func(t *testing.T) { runCase(t, &tr, true) })
}
