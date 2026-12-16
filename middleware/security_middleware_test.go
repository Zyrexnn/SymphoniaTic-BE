package middleware

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
	"github.com/Zyrexnn/SymphoniaTic-be/repositories"
	"github.com/gofiber/fiber/v2"
)

func startLoopbackTestServer(t *testing.T, app *fiber.App) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("gagal membuka listener loopback: %v", err)
	}
	go func() {
		_ = app.Listener(ln)
	}()
	t.Cleanup(func() {
		_ = app.Shutdown()
	})
	return "http://" + ln.Addr().String()
}

func TestBlocklistMiddleware_RejectsActiveAndAllowsExpired(t *testing.T) {
	mgr := NewIPBlocklistManager(&repositories.MockSecurityRepository{}, &repositories.MockAdminUserRepository{})

	future := time.Now().Add(10 * time.Minute)
	_, err := mgr.BlockIP(context.Background(), &models.BlockedIP{
		IPAddress: "203.0.113.10",
		Reason:    "Uji blokir aktif",
		BlockedBy: "superadmin",
		ExpiresAt: &future,
	})
	if err != nil {
		t.Fatalf("BlockIP gagal: %v", err)
	}

	past := time.Now().Add(-1 * time.Minute)
	_, err = mgr.BlockIP(context.Background(), &models.BlockedIP{
		IPAddress: "203.0.113.11",
		Reason:    "Uji blokir kedaluwarsa",
		BlockedBy: "superadmin",
		ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("BlockIP gagal: %v", err)
	}

	t.Setenv("APP_ENV", "development")

	app := fiber.New()
	app.Use(mgr.BlocklistMiddleware())
	app.Get("/ping", func(ctx *fiber.Ctx) error {
		return ctx.SendString("ok")
	})

	baseURL := startLoopbackTestServer(t, app)

	reqBlocked, _ := http.NewRequest("GET", baseURL+"/ping", nil)
	reqBlocked.Header.Set("X-Test-Client-IP", "203.0.113.10")
	respBlocked, err := http.DefaultClient.Do(reqBlocked)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	_ = respBlocked.Body.Close()
	if respBlocked.StatusCode != fiber.StatusForbidden {
		t.Fatalf("Ekspektasi 403 untuk IP diblokir, dapat %d", respBlocked.StatusCode)
	}

	reqExpired, _ := http.NewRequest("GET", baseURL+"/ping", nil)
	reqExpired.Header.Set("X-Test-Client-IP", "203.0.113.11")
	respExpired, err := http.DefaultClient.Do(reqExpired)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	_ = respExpired.Body.Close()
	if respExpired.StatusCode != fiber.StatusOK {
		t.Fatalf("Ekspektasi 200 untuk IP kedaluwarsa, dapat %d", respExpired.StatusCode)
	}
}

func TestResolveClientIP_HeaderOnlyInDevelopment(t *testing.T) {
	mgr := NewIPBlocklistManager(nil, nil)
	app := fiber.New()
	var resolved string
	app.Get("/ip", func(ctx *fiber.Ctx) error {
		resolved = mgr.ResolveClientIP(ctx)
		return ctx.SendString(resolved)
	})
	baseURL := startLoopbackTestServer(t, app)

	t.Setenv("APP_ENV", "production")
	reqProd, _ := http.NewRequest("GET", baseURL+"/ip", nil)
	reqProd.Header.Set("X-Test-Client-IP", "198.51.100.7")
	respProd, err := http.DefaultClient.Do(reqProd)
	if err != nil {
		t.Fatalf("request production gagal: %v", err)
	}
	_ = respProd.Body.Close()
	if resolved == "198.51.100.7" {
		t.Fatalf("Header X-Test-Client-IP tidak boleh dipakai di production")
	}

	t.Setenv("APP_ENV", "development")
	reqDev, _ := http.NewRequest("GET", baseURL+"/ip", nil)
	reqDev.Header.Set("X-Test-Client-IP", "198.51.100.7")
	respDev, err := http.DefaultClient.Do(reqDev)
	if err != nil {
		t.Fatalf("request development gagal: %v", err)
	}
	_ = respDev.Body.Close()
	if resolved != "198.51.100.7" {
		t.Fatalf("Ekspektasi 198.51.100.7 di development, dapat %s", resolved)
	}
}

func TestSecurityAuditMiddleware_LogsAndTriggersAutoBan(t *testing.T) {
	var mu sync.Mutex
	var recordedLogs []models.AuditLog
	var blockedEntries []models.BlockedIP

	auditMock := &repositories.MockAdminUserRepository{
		CreateAuditLogFunc: func(ctx context.Context, logEntry *models.AuditLog) error {
			mu.Lock()
			recordedLogs = append(recordedLogs, *logEntry)
			mu.Unlock()
			return nil
		},
	}
	secMock := &repositories.MockSecurityRepository{
		BlockIPFunc: func(ctx context.Context, entry *models.BlockedIP) (*models.BlockedIP, error) {
			mu.Lock()
			blockedEntries = append(blockedEntries, *entry)
			mu.Unlock()
			return entry, nil
		},
	}

	mgr := NewIPBlocklistManager(secMock, auditMock)
	mgr.AutoBanThreshold = 10
	t.Setenv("APP_ENV", "development")

	app := fiber.New()
	app.Use(mgr.BlocklistMiddleware())
	app.Use(mgr.SecurityAuditMiddleware())
	app.Post("/api/v1/auth/login/password", func(ctx *fiber.Ctx) error {
		return ctx.SendStatus(fiber.StatusUnauthorized)
	})

	for i := 0; i < 10; i++ {
		req := httptest.NewRequest("POST", "/api/v1/auth/login/password", nil)
		req.Header.Set("X-Test-Client-IP", "192.0.2.55")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("app.Test gagal pada iterasi %d: %v", i, err)
		}
		if resp.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("Ekspektasi 401 pada percobaan %d, dapat %d", i+1, resp.StatusCode)
		}
	}

	reqBanned := httptest.NewRequest("POST", "/api/v1/auth/login/password", nil)
	reqBanned.Header.Set("X-Test-Client-IP", "192.0.2.55")
	respBanned, err := app.Test(reqBanned)
	if err != nil {
		t.Fatalf("app.Test ke-11 gagal: %v", err)
	}
	if respBanned.StatusCode != fiber.StatusForbidden {
		t.Fatalf("Ekspektasi 403 setelah auto-ban, dapat %d", respBanned.StatusCode)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(blockedEntries) != 1 || !blockedEntries[0].IsAuto {
		t.Fatalf("Ekspektasi 1 auto-ban entry, dapat %+v", blockedEntries)
	}
	if len(recordedLogs) < 11 {
		t.Fatalf("Ekspektasi minimal 11 audit log (10 AUTH + 1 AUTO_BLOCK_IP), dapat %d", len(recordedLogs))
	}
}

func TestIPBlocklistManager_ConcurrentAccess(t *testing.T) {
	mgr := NewIPBlocklistManager(&repositories.MockSecurityRepository{}, &repositories.MockAdminUserRepository{})
	t.Setenv("APP_ENV", "development")

	app := fiber.New()
	app.Use(mgr.BlocklistMiddleware())
	app.Use(mgr.SecurityAuditMiddleware())
	app.Get("/test", func(ctx *fiber.Ctx) error {
		return ctx.SendStatus(fiber.StatusUnauthorized)
	})

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest("GET", "/test", nil)
			req.Header.Set("X-Test-Client-IP", "198.51.100.88")
			_, _ = app.Test(req)
		}(g)
	}
	wg.Wait()
}

func TestResolveClientIP_TestHeaderOnlyForLoopback(t *testing.T) {
	if got := resolveClientIP("development", "203.0.113.5", "198.51.100.9"); got != "203.0.113.5" {
		t.Fatalf("non-loopback harus memakai IP asli, dapat %q", got)
	}
	if got := resolveClientIP("development", "::1", "198.51.100.9"); got != "198.51.100.9" {
		t.Fatalf("loopback IPv6 harus menerima header uji, dapat %q", got)
	}

	t.Setenv("APP_ENV", "development")
	mgr := NewIPBlocklistManager(&repositories.MockSecurityRepository{}, nil)

	app := fiber.New()
	app.Get("/ip", func(ctx *fiber.Ctx) error {
		return ctx.SendString(mgr.ResolveClientIP(ctx))
	})

	// app.Test mengirim koneksi non-loopback sintetis (0.0.0.0), header uji harus diabaikan.
	req := httptest.NewRequest("GET", "/ip", nil)
	req.Header.Set("X-Test-Client-IP", "198.51.100.9")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test gagal: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	if strings.TrimSpace(string(body)) == "198.51.100.9" {
		t.Fatalf("non-loopback tidak boleh memakai X-Test-Client-IP, dapat %q", string(body))
	}

	baseURL := startLoopbackTestServer(t, app)
	req2, _ := http.NewRequest("GET", baseURL+"/ip", nil)
	req2.Header.Set("X-Test-Client-IP", "198.51.100.9")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("request loopback gagal: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if strings.TrimSpace(string(body2)) != "198.51.100.9" {
		t.Fatalf("loopback harus menerima header uji, dapat %q", string(body2))
	}
}
