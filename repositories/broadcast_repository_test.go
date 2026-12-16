package repositories

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
)

func TestBroadcastRepository_UnsubscribeByTokenSupportsGuests(t *testing.T) {
	ctx := context.Background()

	t.Run("Menolak token kosong dengan ErrNotFound", func(t *testing.T) {
		state := &stubDBState{}
		repo := NewBroadcastRepository(newStubDB(t, state))
		if err := repo.UnsubscribeByToken(ctx, "   "); !errors.Is(err, ErrNotFound) {
			t.Fatalf("ekspektasi ErrNotFound, dapat %v", err)
		}
	})

	t.Run("Memperbarui email_unsubscribes untuk token tamu tanpa akun", func(t *testing.T) {
		state := &stubDBState{
			execRouter: func(query string, args []driver.Value) stubExecResult {
				if strings.Contains(query, "UPDATE users") {
					return stubExecResult{affected: 0}
				}
				if strings.Contains(query, "UPDATE email_unsubscribes") {
					return stubExecResult{affected: 1}
				}
				return stubExecResult{affected: 0}
			},
		}
		repo := NewBroadcastRepository(newStubDB(t, state))
		if err := repo.UnsubscribeByToken(ctx, "guest-tok-1"); err != nil {
			t.Fatalf("UnsubscribeByToken gagal untuk tamu: %v", err)
		}
		var updatedGuestTable bool
		for _, c := range state.calls {
			if strings.Contains(c.query, "UPDATE email_unsubscribes") && strings.Contains(c.query, "opted_out = TRUE") {
				updatedGuestTable = true
			}
		}
		if !updatedGuestTable {
			t.Fatal("ekspektasi UnsubscribeByToken memperbarui email_unsubscribes")
		}
	})
}

func TestBroadcastRepository_ResolveRecipientsFilteredSupportsGuestOptOut(t *testing.T) {
	ctx := context.Background()
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			if strings.Contains(query, "FROM orders o") || strings.Contains(query, "UNION ALL") {
				return stubQueryResult{
					columns: []string{"name", "email_key", "order_code", "unsub_token"},
					rows:    [][]driver.Value{{"Tamu Konser", "tamu@example.com", "SYM-01", ""}},
				}
			}
			if strings.Contains(query, "INSERT INTO email_unsubscribes") {
				return stubQueryResult{
					columns: []string{"token"},
					rows:    [][]driver.Value{{"tok-generated-1"}},
				}
			}
			return stubQueryResult{}
		},
	}

	repo := NewBroadcastRepository(newStubDB(t, state))
	recipients, err := repo.ResolveRecipientsFiltered(ctx, "ALL_CUSTOMERS", "", "", true)
	if err != nil {
		t.Fatalf("ResolveRecipientsFiltered gagal: %v", err)
	}
	if len(recipients) != 1 || strings.TrimSpace(recipients[0].UnsubscribeToken) == "" {
		t.Fatalf("penerima tamu wajib mendapat unsubscribeToken, dapat %+v", recipients)
	}

	var selectSQL string
	var upsertedUnsub bool
	for _, c := range state.calls {
		if strings.Contains(c.query, "UNION ALL") {
			selectSQL = c.query
		}
		if strings.Contains(c.query, "INSERT INTO email_unsubscribes") {
			upsertedUnsub = true
		}
	}
	if !strings.Contains(selectSQL, "email_unsubscribes") || !strings.Contains(selectSQL, "opted_out") {
		t.Fatalf("query ALL_CUSTOMERS dengan excludePromoOptOut harus memeriksa email_unsubscribes.opted_out: %s", selectSQL)
	}
	if !upsertedUnsub {
		t.Fatal("penerima tamu tanpa token harus dibuatkan baris di email_unsubscribes")
	}
}
