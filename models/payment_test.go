package models

import "testing"

func TestPaymentMethodHelpers(t *testing.T) {
	validMethods := []string{"BCA_VA", "MANDIRI_VA", "BNI_VA", "BRI_VA", "GOPAY", "OVO", "DANA", "QRIS", " gopay "}
	for _, m := range validMethods {
		if !IsValidPaymentMethod(m) {
			t.Errorf("IsValidPaymentMethod(%q) = false, ekspektasi true", m)
		}
	}

	invalidMethods := []string{"", "   ", "SANDBOX_PAYMENT", "CRYPTO", "TRANSFER_MANUAL"}
	for _, m := range invalidMethods {
		if IsValidPaymentMethod(m) {
			t.Errorf("IsValidPaymentMethod(%q) = true, ekspektasi false", m)
		}
	}

	if !IsEWalletPaymentMethod("GOPAY") || !IsEWalletPaymentMethod("ovo") || !IsEWalletPaymentMethod(" DANA ") {
		t.Error("GOPAY, OVO, dan DANA harus dikenali sebagai E-Wallet")
	}
	if IsEWalletPaymentMethod("BCA_VA") || IsEWalletPaymentMethod("QRIS") || IsEWalletPaymentMethod("") {
		t.Error("BCA_VA, QRIS, dan string kosong tidak boleh dikenali sebagai E-Wallet")
	}

	labelCases := map[string]string{
		"BCA_VA":          "BCA Virtual Account",
		"MANDIRI_VA":      "Mandiri Virtual Account",
		"GOPAY":           "GoPay",
		"QRIS":            "QRIS",
		"SANDBOX_PAYMENT": "Simulasi Pembayaran",
		"":                "Simulasi Pembayaran",
	}
	for input, expected := range labelCases {
		if got := FormatPaymentMethodLabel(input); got != expected {
			t.Errorf("FormatPaymentMethodLabel(%q) = %q, ekspektasi %q", input, got, expected)
		}
	}

	bankCases := map[string]string{
		"BCA_VA":     "Bank BCA",
		"MANDIRI_VA": "Bank Mandiri",
		"BNI_VA":     "Bank BNI",
		"BRI_VA":     "Bank BRI",
		"GOPAY":      "GoPay",
		"QRIS":       "",
	}
	for input, expected := range bankCases {
		if got := DefaultBankNameFromPaymentMethod(input); got != expected {
			t.Errorf("DefaultBankNameFromPaymentMethod(%q) = %q, ekspektasi %q", input, got, expected)
		}
	}
}

func TestMidtransPaymentHelpers(t *testing.T) {
	if !IsValidPaymentMethod("MIDTRANS_SNAP") {
		t.Error("MIDTRANS_SNAP harus valid sebagai metode pembayaran")
	}
	if !IsValidPaymentMethod("CREDIT_CARD") {
		t.Error("CREDIT_CARD harus valid sebagai metode pembayaran")
	}
	if got := FormatPaymentMethodLabel("MIDTRANS_SNAP"); got != "Midtrans Snap" {
		t.Errorf("FormatPaymentMethodLabel(MIDTRANS_SNAP) = %q, ekspektasi 'Midtrans Snap'", got)
	}
	if got := FormatPaymentMethodLabel("CREDIT_CARD"); got != "Kartu Kredit / Debit" {
		t.Errorf("FormatPaymentMethodLabel(CREDIT_CARD) = %q, ekspektasi 'Kartu Kredit / Debit'", got)
	}

	mapCases := []struct {
		paymentType string
		bank        string
		fallback    string
		expected    string
	}{
		{"bank_transfer", "bca", "QRIS", "BCA_VA"},
		{"bank_transfer", "bni", "", "BNI_VA"},
		{"bank_transfer", "bri", "", "BRI_VA"},
		{"echannel", "", "QRIS", "MANDIRI_VA"},
		{"gopay", "", "", "GOPAY"},
		{"qris", "", "", "QRIS"},
		{"dana", "", "", "DANA"},
		{"credit_card", "", "BCA_VA", "CREDIT_CARD"},
		{"unknown_type", "", "BCA_VA", "BCA_VA"},
		{"", "", "GOPAY", "GOPAY"},
	}
	for _, tc := range mapCases {
		if got := MapMidtransPaymentMethod(tc.paymentType, tc.bank, tc.fallback); got != tc.expected {
			t.Errorf("MapMidtransPaymentMethod(%q, %q, %q) = %q, ekspektasi %q", tc.paymentType, tc.bank, tc.fallback, got, tc.expected)
		}
	}

	enabledCases := []struct {
		method   string
		expected []string
	}{
		{"BCA_VA", []string{"bca_va"}},
		{"MANDIRI_VA", []string{"echannel"}},
		{"BNI_VA", []string{"bni_va"}},
		{"BRI_VA", []string{"bri_va"}},
		{"GOPAY", []string{"gopay"}},
		{"QRIS", []string{"other_qris", "gopay"}},
		{"MIDTRANS_SNAP", nil},
	}
	for _, tc := range enabledCases {
		got := MidtransEnabledPayments(tc.method)
		if len(got) != len(tc.expected) {
			t.Errorf("MidtransEnabledPayments(%q) = %v, ekspektasi %v", tc.method, got, tc.expected)
			continue
		}
		for i := range got {
			if got[i] != tc.expected[i] {
				t.Errorf("MidtransEnabledPayments(%q)[%d] = %q, ekspektasi %q", tc.method, i, got[i], tc.expected[i])
			}
		}
	}
}
