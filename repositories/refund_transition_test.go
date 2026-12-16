package repositories

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
)

func TestValidateRefundStatusTransition(t *testing.T) {
	cases := []struct {
		name    string
		current string
		target  string
		wantErr bool
	}{
		{"PENDING ke APPROVED boleh", "PENDING", "APPROVED", false},
		{"PENDING ke REJECTED boleh", "PENDING", "REJECTED", false},
		{"APPROVED ke COMPLETED boleh", "APPROVED", "COMPLETED", false},
		{"APPROVED ke REJECTED ditolak", "APPROVED", "REJECTED", true},
		{"COMPLETED final", "COMPLETED", "REJECTED", true},
		{"WITHDRAWN final", "WITHDRAWN", "APPROVED", true},
		{"REJECTED final", "REJECTED", "APPROVED", true},
		{"status tidak dikenal ditolak", "PENDING", "UNKNOWN", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRefundStatusTransition(tc.current, tc.target)
			if tc.wantErr && !errors.Is(err, ErrInvalidOrderStatusTransition) {
				t.Fatalf("ekspektasi ErrInvalidOrderStatusTransition, dapat %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ekspektasi nil, dapat %v", err)
			}
		})
	}
}

func TestSubmitDirectUserRefund_RejectsCheckedInSeats(t *testing.T) {
	ctx := context.Background()
	state := &stubDBState{
		queryRouter: func(query string, args []driver.Value) stubQueryResult {
			if strings.Contains(query, "FROM orders WHERE id = $1 FOR UPDATE") {
				return stubQueryResult{
					columns: []string{"status", "checked_in_seats"},
					rows:    [][]driver.Value{{"ISSUED", "A1"}},
				}
			}
			return stubQueryResult{}
		},
	}

	repo := NewRefundRepository(newStubDB(t, state))
	_, err := repo.SubmitDirectUserRefund(ctx, &models.OrderRecord{
		ID:        "ord-1",
		OrderCode: "SYM-001",
		UserEmail: "user@example.com",
	}, &models.SubmitUserRefundInput{
		BankName:      "BCA",
		AccountNumber: "12345678",
		AccountHolder: "Budi",
		Reason:        "Batal",
	})
	if !errors.Is(err, ErrTicketInvalid) {
		t.Fatalf("ekspektasi ErrTicketInvalid untuk tiket yang sudah memiliki checked_in_seats, dapat %v", err)
	}
}
