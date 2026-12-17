package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

func getPositiveIntEnv(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func EventCompletionGraceDuration() time.Duration {
	return time.Duration(getPositiveIntEnv("EVENT_COMPLETION_GRACE_HOURS", 6)) * time.Hour
}

func RefundCutoffDuration() time.Duration {
	return time.Duration(getPositiveIntEnv("REFUND_CUTOFF_HOURS", 24)) * time.Hour
}

func AuthOTPTTL() time.Duration {
	return time.Duration(getPositiveIntEnv("AUTH_OTP_TTL_MINUTES", 5)) * time.Minute
}

func RefundOTPTTL() time.Duration {
	return time.Duration(getPositiveIntEnv("REFUND_OTP_TTL_MINUTES", 10)) * time.Minute
}

func ResetTokenTTL() time.Duration {
	return time.Duration(getPositiveIntEnv("RESET_TOKEN_TTL_MINUTES", 15)) * time.Minute
}

func JWTExpiryDuration() time.Duration {
	return time.Duration(getPositiveIntEnv("JWT_EXPIRY_HOURS", 24)) * time.Hour
}

func MaxTicketsPerOrder() int {
	return getPositiveIntEnv("MAX_TICKETS_PER_ORDER", 4)
}

func MaxGuestTicketsPerOrder() int {
	return getPositiveIntEnv("MAX_GUEST_TICKETS_PER_ORDER", 2)
}
