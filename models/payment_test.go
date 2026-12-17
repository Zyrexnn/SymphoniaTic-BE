package models

import "testing"

func TestResolveInitialPaymentMethod(t *testing.T) {
	cases := []struct {
		totalPrice float64
		want       string
	}{
		{250000, PaymentMethodMidtransSnap},
		{0, PaymentMethodFree},
		{-1, PaymentMethodFree},
	}
	for _, tc := range cases {
		if got := ResolveInitialPaymentMethod(tc.totalPrice); got != tc.want {
			t.Errorf("ResolveInitialPaymentMethod(%.2f) = %q, ekspektasi %q", tc.totalPrice, got, tc.want)
		}
	}
}

func TestPaymentMethodHelpers(t *testing.T) {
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
		{"unknown_type", "", "BCA_VA", "UNKNOWN_TYPE"},
		{"", "", "GOPAY", "GOPAY"},
	}
	for _, tc := range mapCases {
		if got := MapMidtransPaymentMethod(tc.paymentType, tc.bank, tc.fallback); got != tc.expected {
			t.Errorf("MapMidtransPaymentMethod(%q, %q, %q) = %q, ekspektasi %q", tc.paymentType, tc.bank, tc.fallback, got, tc.expected)
		}
	}
}

func TestMapMidtransPaymentMethod_NewTypes(t *testing.T) {
	cases := []struct {
		paymentType string
		bank        string
		fallback    string
		want        string
	}{
		{"shopeepay", "", "MIDTRANS_SNAP", "SHOPEEPAY"},
		{"cstore", "", "MIDTRANS_SNAP", "CSTORE"},
		{"akulaku", "", "MIDTRANS_SNAP", "AKULAKU"},
		{"bca_klikpay", "", "MIDTRANS_SNAP", "BCA_KLIKPAY"},
		{"", "", "MIDTRANS_SNAP", "MIDTRANS_SNAP"},
		{"", "", "", "MIDTRANS_SNAP"},
		{"gopay", "", "BRI_VA", "GOPAY"},
		{"bank_transfer", "permata", "MIDTRANS_SNAP", "PERMATA_VA"},
		{"bank_transfer", "cimb", "MIDTRANS_SNAP", "CIMB_VA"},
	}
	for _, tc := range cases {
		if got := MapMidtransPaymentMethod(tc.paymentType, tc.bank, tc.fallback); got != tc.want {
			t.Errorf("MapMidtransPaymentMethod(%q, %q, %q) = %q, ekspektasi %q", tc.paymentType, tc.bank, tc.fallback, got, tc.want)
		}
	}
}

func TestFormatPaymentMethodLabel_FreeAndNew(t *testing.T) {
	cases := map[string]string{
		"FREE":      "Gratis (Promo)",
		"SHOPEEPAY": "ShopeePay",
		"CSTORE":        "Alfamart / Indomaret",
		"AKULAKU":       "Akulaku PayLater",
		"PERMATA_VA":    "Permata Virtual Account",
		"CIMB_VA":       "CIMB Niaga Virtual Account",
		"BANK_TRANSFER": "Virtual Account",
	}
	for method, want := range cases {
		if got := FormatPaymentMethodLabel(method); got != want {
			t.Errorf("FormatPaymentMethodLabel(%q) = %q, ekspektasi %q", method, got, want)
		}
	}
}

func TestNormalizeRefundAccountNumber(t *testing.T) {
	if !IsEWalletPaymentMethod("SHOPEEPAY") {
		t.Error("SHOPEEPAY harus dikenali sebagai E-Wallet")
	}

	got, err := NormalizeRefundAccountNumber("0812-3456 7890", true)
	if err != nil || got != "081234567890" {
		t.Fatalf("NormalizeRefundAccountNumber e-wallet valid gagal: got=%q err=%v", got, err)
	}
	if _, err := NormalizeRefundAccountNumber("12345678", true); err == nil {
		t.Error("8 digit e-wallet harus ditolak")
	}
	if _, err := NormalizeRefundAccountNumber("1234567890123456", true); err == nil {
		t.Error("16 digit e-wallet harus ditolak")
	}
	if _, err := NormalizeRefundAccountNumber("12ab5", false); err == nil {
		t.Error("rekening dengan huruf dan hanya 3 digit harus ditolak")
	}
	if _, err := NormalizeRefundAccountNumber("12345abc", false); err == nil {
		t.Error("rekening dengan huruf meskipun 5 digit harus ditolak")
	}
	if _, err := NormalizeRefundAccountNumber("08123456789abc", true); err == nil {
		t.Error("nomor e-wallet dengan huruf harus ditolak")
	}
	if _, err := NormalizeRefundAccountNumber("1234****5678", false); err == nil {
		t.Error("nomor rekening tersamarkan dengan asterisk harus ditolak")
	}
	gotBank, err := NormalizeRefundAccountNumber("1234567890", false)
	if err != nil || gotBank != "1234567890" {
		t.Fatalf("NormalizeRefundAccountNumber bank valid gagal: got=%q err=%v", gotBank, err)
	}
}
