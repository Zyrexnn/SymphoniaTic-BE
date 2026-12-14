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
