package config_test

import (
	"testing"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/config"
)

func TestRuntimePolicy_Defaults(t *testing.T) {
	keys := []string{
		"EVENT_COMPLETION_GRACE_HOURS",
		"REFUND_CUTOFF_HOURS",
		"AUTH_OTP_TTL_MINUTES",
		"REFUND_OTP_TTL_MINUTES",
		"RESET_TOKEN_TTL_MINUTES",
		"JWT_EXPIRY_HOURS",
		"MAX_TICKETS_PER_ORDER",
		"MAX_GUEST_TICKETS_PER_ORDER",
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}

	if got := config.EventCompletionGraceDuration(); got != 6*time.Hour {
		t.Errorf("EventCompletionGraceDuration default: diharapkan 6h, didapat %v", got)
	}
	if got := config.RefundCutoffDuration(); got != 24*time.Hour {
		t.Errorf("RefundCutoffDuration default: diharapkan 24h, didapat %v", got)
	}
	if got := config.AuthOTPTTL(); got != 5*time.Minute {
		t.Errorf("AuthOTPTTL default: diharapkan 5m, didapat %v", got)
	}
	if got := config.RefundOTPTTL(); got != 10*time.Minute {
		t.Errorf("RefundOTPTTL default: diharapkan 10m, didapat %v", got)
	}
	if got := config.ResetTokenTTL(); got != 15*time.Minute {
		t.Errorf("ResetTokenTTL default: diharapkan 15m, didapat %v", got)
	}
	if got := config.JWTExpiryDuration(); got != 24*time.Hour {
		t.Errorf("JWTExpiryDuration default: diharapkan 24h, didapat %v", got)
	}
	if got := config.MaxTicketsPerOrder(); got != 4 {
		t.Errorf("MaxTicketsPerOrder default: diharapkan 4, didapat %d", got)
	}
	if got := config.MaxGuestTicketsPerOrder(); got != 2 {
		t.Errorf("MaxGuestTicketsPerOrder default: diharapkan 2, didapat %d", got)
	}
}

func TestRuntimePolicy_CustomAndInvalidValues(t *testing.T) {
	t.Run("Menerima nilai positif kustom dari env", func(t *testing.T) {
		t.Setenv("EVENT_COMPLETION_GRACE_HOURS", "8")
		t.Setenv("REFUND_CUTOFF_HOURS", "12")
		t.Setenv("AUTH_OTP_TTL_MINUTES", "7")
		t.Setenv("REFUND_OTP_TTL_MINUTES", "15")
		t.Setenv("RESET_TOKEN_TTL_MINUTES", "20")
		t.Setenv("JWT_EXPIRY_HOURS", "48")
		t.Setenv("MAX_TICKETS_PER_ORDER", "6")
		t.Setenv("MAX_GUEST_TICKETS_PER_ORDER", "3")

		if got := config.EventCompletionGraceDuration(); got != 8*time.Hour {
			t.Errorf("diharapkan 8h, didapat %v", got)
		}
		if got := config.RefundCutoffDuration(); got != 12*time.Hour {
			t.Errorf("diharapkan 12h, didapat %v", got)
		}
		if got := config.AuthOTPTTL(); got != 7*time.Minute {
			t.Errorf("diharapkan 7m, didapat %v", got)
		}
		if got := config.RefundOTPTTL(); got != 15*time.Minute {
			t.Errorf("diharapkan 15m, didapat %v", got)
		}
		if got := config.ResetTokenTTL(); got != 20*time.Minute {
			t.Errorf("diharapkan 20m, didapat %v", got)
		}
		if got := config.JWTExpiryDuration(); got != 48*time.Hour {
			t.Errorf("diharapkan 48h, didapat %v", got)
		}
		if got := config.MaxTicketsPerOrder(); got != 6 {
			t.Errorf("diharapkan 6, didapat %d", got)
		}
		if got := config.MaxGuestTicketsPerOrder(); got != 3 {
			t.Errorf("diharapkan 3, didapat %d", got)
		}
	})

	t.Run("Fallback ke default saat nilai env tidak valid atau <= 0", func(t *testing.T) {
		t.Setenv("EVENT_COMPLETION_GRACE_HOURS", "abc")
		t.Setenv("REFUND_CUTOFF_HOURS", "0")
		t.Setenv("AUTH_OTP_TTL_MINUTES", "-5")
		t.Setenv("REFUND_OTP_TTL_MINUTES", "invalid")
		t.Setenv("RESET_TOKEN_TTL_MINUTES", "0")
		t.Setenv("JWT_EXPIRY_HOURS", "-1")
		t.Setenv("MAX_TICKETS_PER_ORDER", "0")
		t.Setenv("MAX_GUEST_TICKETS_PER_ORDER", "-2")

		if got := config.EventCompletionGraceDuration(); got != 6*time.Hour {
			t.Errorf("diharapkan fallback 6h, didapat %v", got)
		}
		if got := config.RefundCutoffDuration(); got != 24*time.Hour {
			t.Errorf("diharapkan fallback 24h, didapat %v", got)
		}
		if got := config.AuthOTPTTL(); got != 5*time.Minute {
			t.Errorf("diharapkan fallback 5m, didapat %v", got)
		}
		if got := config.RefundOTPTTL(); got != 10*time.Minute {
			t.Errorf("diharapkan fallback 10m, didapat %v", got)
		}
		if got := config.ResetTokenTTL(); got != 15*time.Minute {
			t.Errorf("diharapkan fallback 15m, didapat %v", got)
		}
		if got := config.JWTExpiryDuration(); got != 24*time.Hour {
			t.Errorf("diharapkan fallback 24h, didapat %v", got)
		}
		if got := config.MaxTicketsPerOrder(); got != 4 {
			t.Errorf("diharapkan fallback 4, didapat %d", got)
		}
		if got := config.MaxGuestTicketsPerOrder(); got != 2 {
			t.Errorf("diharapkan fallback 2, didapat %d", got)
		}
	})
}
