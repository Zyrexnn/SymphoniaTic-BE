package database

import "testing"

func TestResolveStaffSeedPassword(t *testing.T) {
	t.Run("Menolak fallback kata sandi default pada mode produksi", func(t *testing.T) {
		pwd, ok := resolveStaffSeedPassword("", "123", true)
		if ok || pwd != "" {
			t.Fatalf("Ekspektasi ditolak di produksi saat env kosong, dapat (%q, %v)", pwd, ok)
		}
	})

	t.Run("Menerima kata sandi eksplisit dari env pada mode produksi", func(t *testing.T) {
		pwd, ok := resolveStaffSeedPassword("SuperSecret!2026", "123", true)
		if !ok || pwd != "SuperSecret!2026" {
			t.Fatalf("Ekspektasi menerima env eksplisit, dapat (%q, %v)", pwd, ok)
		}
	})

	t.Run("Mengizinkan fallback kata sandi default pada mode non-produksi", func(t *testing.T) {
		pwd, ok := resolveStaffSeedPassword("", "123", false)
		if !ok || pwd != "123" {
			t.Fatalf("Ekspektasi fallback 123 di non-produksi, dapat (%q, %v)", pwd, ok)
		}
	})
}

func TestIsProductionSeedEnvironment(t *testing.T) {
	t.Run("True saat APP_ENV=production", func(t *testing.T) {
		t.Setenv("APP_ENV", "production")
		t.Setenv("MIDTRANS_IS_PRODUCTION", "false")
		if !isProductionSeedEnvironment() {
			t.Fatal("Ekspektasi true saat APP_ENV=production")
		}
	})

	t.Run("True saat MIDTRANS_IS_PRODUCTION=true", func(t *testing.T) {
		t.Setenv("APP_ENV", "")
		t.Setenv("MIDTRANS_IS_PRODUCTION", "true")
		if !isProductionSeedEnvironment() {
			t.Fatal("Ekspektasi true saat MIDTRANS_IS_PRODUCTION=true")
		}
	})

	t.Run("False pada mode pengembangan lokal", func(t *testing.T) {
		t.Setenv("APP_ENV", "development")
		t.Setenv("MIDTRANS_IS_PRODUCTION", "false")
		if isProductionSeedEnvironment() {
			t.Fatal("Ekspektasi false pada mode development")
		}
	})
}
