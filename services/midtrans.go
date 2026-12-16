package services

import (
	"bytes"
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
)

const (
	midtransSandboxSnapURL    = "https://app.sandbox.midtrans.com"
	midtransProductionSnapURL = "https://app.midtrans.com"
	midtransSandboxCoreURL    = "https://api.sandbox.midtrans.com"
	midtransProductionCoreURL = "https://api.midtrans.com"
)

var (
	ErrMidtransNotConfigured      = errors.New("layanan pembayaran Midtrans belum dikonfigurasi pada server")
	ErrMidtransTransactionNotFound = errors.New("transaksi belum tercatat di Midtrans")
)

type MidtransConfig struct {
	ServerKey             string
	ClientKey             string
	SignatureSecretKey    string
	SnapBaseURL           string
	CoreBaseURL           string
	IsProduction          bool
	StrictEnabledPayments bool
	ExpiryMinutes         int
}

type SnapTransactionResult struct {
	Token       string
	RedirectURL string
	ExpiredAt   time.Time
}

type MidtransVANumber struct {
	Bank     string `json:"bank"`
	VANumber string `json:"va_number"`
}

type MidtransNotification struct {
	OrderID           string             `json:"order_id"`
	StatusCode        string             `json:"status_code"`
	GrossAmount       string             `json:"gross_amount"`
	TransactionStatus string             `json:"transaction_status"`
	FraudStatus       string             `json:"fraud_status"`
	TransactionID     string             `json:"transaction_id"`
	PaymentType       string             `json:"payment_type"`
	SignatureKey      string             `json:"signature_key"`
	VANumbers         []MidtransVANumber `json:"va_numbers,omitempty"`
	BillKey           string             `json:"bill_key,omitempty"`
	BillerCode        string             `json:"biller_code,omitempty"`
	StatusMessage     string             `json:"status_message,omitempty"`
}

func (n *MidtransNotification) PrimaryBank() string {
	if n == nil {
		return ""
	}
	if len(n.VANumbers) > 0 {
		return strings.ToLower(strings.TrimSpace(n.VANumbers[0].Bank))
	}
	if strings.EqualFold(strings.TrimSpace(n.PaymentType), "echannel") {
		return "mandiri"
	}
	return ""
}

type MidtransService interface {
	CreateSnapTransaction(ctx context.Context, order *models.OrderRecord) (*SnapTransactionResult, error)
	GetTransactionStatus(ctx context.Context, orderCode string) (*MidtransNotification, error)
	CancelTransaction(ctx context.Context, orderCode string) error
	ExpireTransaction(ctx context.Context, orderCode string) error
	VerifyNotificationSignature(notif *MidtransNotification) bool
	IsConfigured() bool
	IsProduction() bool
}

type midtransClient struct {
	cfg        MidtransConfig
	httpClient *http.Client
}

func NewMidtransServiceFromEnv() MidtransService {
	isProd := strings.EqualFold(strings.TrimSpace(os.Getenv("MIDTRANS_IS_PRODUCTION")), "true")
	strictEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("MIDTRANS_STRICT_ENABLED_PAYMENTS")), "true")

	expiryMinutes := 15
	if rawExp := strings.TrimSpace(os.Getenv("MIDTRANS_EXPIRY_MINUTES")); rawExp != "" {
		if parsed, err := strconv.Atoi(rawExp); err == nil && parsed > 0 {
			expiryMinutes = parsed
		}
	}

	snapBase := midtransSandboxSnapURL
	coreBase := midtransSandboxCoreURL
	if isProd {
		snapBase = midtransProductionSnapURL
		coreBase = midtransProductionCoreURL
	}

	return NewMidtransService(MidtransConfig{
		ServerKey:             strings.TrimSpace(os.Getenv("MIDTRANS_SERVER_KEY")),
		ClientKey:             strings.TrimSpace(os.Getenv("MIDTRANS_CLIENT_KEY")),
		SignatureSecretKey:    strings.TrimSpace(os.Getenv("MIDTRANS_SIGNATURE_SECRET_KEY")),
		SnapBaseURL:           snapBase,
		CoreBaseURL:           coreBase,
		IsProduction:          isProd,
		StrictEnabledPayments: strictEnabled,
		ExpiryMinutes:         expiryMinutes,
	}, nil)
}

func NewMidtransService(cfg MidtransConfig, httpClient *http.Client) MidtransService {
	if cfg.SnapBaseURL == "" {
		if cfg.IsProduction {
			cfg.SnapBaseURL = midtransProductionSnapURL
		} else {
			cfg.SnapBaseURL = midtransSandboxSnapURL
		}
	}
	if cfg.CoreBaseURL == "" {
		if cfg.IsProduction {
			cfg.CoreBaseURL = midtransProductionCoreURL
		} else {
			cfg.CoreBaseURL = midtransSandboxCoreURL
		}
	}
	cfg.SnapBaseURL = strings.TrimRight(cfg.SnapBaseURL, "/")
	cfg.CoreBaseURL = strings.TrimRight(cfg.CoreBaseURL, "/")
	if cfg.ExpiryMinutes <= 0 {
		cfg.ExpiryMinutes = 15
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	return &midtransClient{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

func (c *midtransClient) IsConfigured() bool {
	return strings.TrimSpace(c.cfg.ServerKey) != ""
}

func (c *midtransClient) IsProduction() bool {
	return c.cfg.IsProduction
}

func (c *midtransClient) authHeader() string {
	encoded := base64.StdEncoding.EncodeToString([]byte(c.cfg.ServerKey + ":"))
	return "Basic " + encoded
}

type snapItemDetail struct {
	ID       string `json:"id"`
	Price    int64  `json:"price"`
	Quantity int    `json:"quantity"`
	Name     string `json:"name"`
}

func truncateMidtransText(value string, maxLen int) string {
	trimmed := strings.TrimSpace(value)
	runes := []rune(trimmed)
	if len(runes) <= maxLen {
		return trimmed
	}
	return string(runes[:maxLen])
}

func buildSnapItemDetails(order *models.OrderRecord, grossAmount int64) []snapItemDetail {
	qty := order.Quantity
	if qty <= 0 {
		qty = 1
	}

	subtotal := int64(math.Round(order.TotalPrice + order.DiscountAmount))
	if subtotal < grossAmount {
		subtotal = grossAmount
	}

	unitPrice := subtotal / int64(qty)
	ticketLineTotal := unitPrice * int64(qty)

	itemName := truncateMidtransText(fmt.Sprintf("%s - %s", order.EventTitle, order.CategoryName), 50)
	if itemName == "" || itemName == "-" {
		itemName = "Tiket Konser SymphoniaTic"
	}

	items := []snapItemDetail{
		{
			ID:       truncateMidtransText("TICKET-"+order.OrderCode, 50),
			Price:    unitPrice,
			Quantity: qty,
			Name:     itemName,
		},
	}

	// Selisih antara total item tiket dan gross_amount dicatat sebagai baris diskon/penyesuaian agar validasi Snap selalu cocok
	diff := grossAmount - ticketLineTotal
	if diff != 0 {
		label := "Penyesuaian Harga"
		itemID := "ADJUSTMENT"
		if diff < 0 {
			if strings.TrimSpace(order.PromoCode) != "" {
				label = truncateMidtransText("Diskon Promo "+order.PromoCode, 50)
				itemID = truncateMidtransText("PROMO-"+order.PromoCode, 50)
			} else {
				label = "Diskon Promo"
				itemID = "PROMO-DISCOUNT"
			}
		}
		items = append(items, snapItemDetail{
			ID:       itemID,
			Price:    diff,
			Quantity: 1,
			Name:     label,
		})
	}

	return items
}

func (c *midtransClient) CreateSnapTransaction(ctx context.Context, order *models.OrderRecord) (*SnapTransactionResult, error) {
	if !c.IsConfigured() {
		return nil, ErrMidtransNotConfigured
	}
	if order == nil || strings.TrimSpace(order.OrderCode) == "" {
		return nil, errors.New("data pesanan tidak valid untuk pembuatan transaksi Midtrans")
	}

	grossAmount := int64(math.Round(order.TotalPrice))
	if grossAmount <= 0 {
		return nil, errors.New("nominal transaksi Midtrans harus lebih besar dari nol")
	}

	jakartaLoc := time.FixedZone("WIB", 7*60*60)
	now := time.Now().In(jakartaLoc)
	expiredAt := now.Add(time.Duration(c.cfg.ExpiryMinutes) * time.Minute)

	customerDetails := map[string]string{
		"first_name": truncateMidtransText(order.UserName, 50),
		"email":      strings.TrimSpace(order.UserEmail),
	}
	if phone := strings.TrimSpace(order.PaymentAccount); phone != "" && models.IsEWalletPaymentMethod(order.PaymentMethod) {
		customerDetails["phone"] = phone
	}

	payload := map[string]interface{}{
		"transaction_details": map[string]interface{}{
			"order_id":     order.OrderCode,
			"gross_amount": grossAmount,
		},
		"customer_details": customerDetails,
		"item_details":     buildSnapItemDetails(order, grossAmount),
		"credit_card": map[string]bool{
			"secure": true,
		},
		"expiry": map[string]interface{}{
			"start_time": now.Format("2006-01-02 15:04:05 -0700"),
			"unit":       "minutes",
			"duration":   c.cfg.ExpiryMinutes,
		},
	}

	if c.cfg.StrictEnabledPayments {
		if enabled := models.MidtransEnabledPayments(order.PaymentMethod); len(enabled) > 0 {
			payload["enabled_payments"] = enabled
		}
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("gagal menyusun payload transaksi Midtrans: %w", err)
	}

	endpoint := c.cfg.SnapBaseURL + "/snap/v1/transactions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("gagal membuat request Midtrans Snap: %w", err)
	}
	req.Header.Set("Authorization", c.authHeader())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gagal menghubungi Midtrans Snap API: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("gagal membaca respons Midtrans Snap: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errPayload struct {
			ErrorMessages []string `json:"error_messages"`
		}
		_ = json.Unmarshal(respBody, &errPayload)
		if len(errPayload.ErrorMessages) > 0 {
			return nil, fmt.Errorf("Midtrans Snap menolak transaksi (%d): %s", resp.StatusCode, strings.Join(errPayload.ErrorMessages, "; "))
		}
		return nil, fmt.Errorf("Midtrans Snap mengembalikan status HTTP %d", resp.StatusCode)
	}

	var snapResp struct {
		Token       string `json:"token"`
		RedirectURL string `json:"redirect_url"`
	}
	if err := json.Unmarshal(respBody, &snapResp); err != nil {
		return nil, fmt.Errorf("gagal mengurai respons Midtrans Snap: %w", err)
	}
	if strings.TrimSpace(snapResp.Token) == "" {
		return nil, errors.New("Midtrans Snap tidak mengembalikan token transaksi")
	}

	return &SnapTransactionResult{
		Token:       strings.TrimSpace(snapResp.Token),
		RedirectURL: strings.TrimSpace(snapResp.RedirectURL),
		ExpiredAt:   expiredAt,
	}, nil
}

func (c *midtransClient) GetTransactionStatus(ctx context.Context, orderCode string) (*MidtransNotification, error) {
	if !c.IsConfigured() {
		return nil, ErrMidtransNotConfigured
	}
	cleanCode := strings.TrimSpace(orderCode)
	if cleanCode == "" {
		return nil, errors.New("kode pesanan wajib diisi untuk memeriksa status Midtrans")
	}

	endpoint := fmt.Sprintf("%s/v2/%s/status", c.cfg.CoreBaseURL, url.PathEscape(cleanCode))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("gagal membuat request status Midtrans: %w", err)
	}
	req.Header.Set("Authorization", c.authHeader())
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gagal menghubungi Midtrans Status API: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("gagal membaca respons status Midtrans: %w", err)
	}

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrMidtransTransactionNotFound
	}

	var statusResp MidtransNotification
	if err := json.Unmarshal(respBody, &statusResp); err != nil {
		return nil, fmt.Errorf("gagal mengurai respons status Midtrans: %w", err)
	}

	if statusResp.StatusCode == "404" {
		return nil, ErrMidtransTransactionNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Midtrans Status API mengembalikan HTTP %d (%s)", resp.StatusCode, statusResp.StatusMessage)
	}

	return &statusResp, nil
}

func (c *midtransClient) postOrderAction(ctx context.Context, orderCode, action string) error {
	if !c.IsConfigured() {
		return ErrMidtransNotConfigured
	}
	cleanCode := strings.TrimSpace(orderCode)
	if cleanCode == "" {
		return errors.New("kode pesanan wajib diisi")
	}

	endpoint := fmt.Sprintf("%s/v2/%s/%s", c.cfg.CoreBaseURL, url.PathEscape(cleanCode), action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return fmt.Errorf("gagal membuat request Midtrans %s: %w", action, err)
	}
	req.Header.Set("Authorization", c.authHeader())
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("gagal menghubungi Midtrans %s API: %w", action, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("gagal membaca respons Midtrans %s: %w", action, err)
	}

	if resp.StatusCode == http.StatusNotFound {
		return ErrMidtransTransactionNotFound
	}

	var actionResp MidtransNotification
	_ = json.Unmarshal(respBody, &actionResp)
	if actionResp.StatusCode == "404" {
		return ErrMidtransTransactionNotFound
	}
	// HTTP 412 menandakan transaksi di Midtrans sudah berada pada status terminal (misal sudah cancel/expire)
	if resp.StatusCode == http.StatusPreconditionFailed || actionResp.StatusCode == "412" {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Midtrans %s API mengembalikan HTTP %d (%s)", action, resp.StatusCode, actionResp.StatusMessage)
	}

	return nil
}

func (c *midtransClient) CancelTransaction(ctx context.Context, orderCode string) error {
	return c.postOrderAction(ctx, orderCode, "cancel")
}

func (c *midtransClient) ExpireTransaction(ctx context.Context, orderCode string) error {
	return c.postOrderAction(ctx, orderCode, "expire")
}

func (c *midtransClient) VerifyNotificationSignature(notif *MidtransNotification) bool {
	if notif == nil {
		return false
	}
	provided := strings.ToLower(strings.TrimSpace(notif.SignatureKey))
	if provided == "" || notif.OrderID == "" || notif.StatusCode == "" || notif.GrossAmount == "" {
		return false
	}

	// Menggunakan SignatureSecretKey sebagai kunci utama sesuai pembaruan Midtrans, dengan fallback ke ServerKey bila belum disetel
	secretKey := strings.TrimSpace(c.cfg.SignatureSecretKey)
	if secretKey == "" {
		secretKey = strings.TrimSpace(c.cfg.ServerKey)
	}
	if secretKey == "" {
		return false
	}

	rawInput := notif.OrderID + notif.StatusCode + notif.GrossAmount + secretKey
	sum := sha512.Sum512([]byte(rawInput))
	expected := hex.EncodeToString(sum[:])

	if subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1 {
		return true
	}

	// Saat masa transisi atau rotasi kunci, izinkan juga pencocokan terhadap ServerKey apabila berbeda dari SignatureSecretKey
	if fallbackKey := strings.TrimSpace(c.cfg.ServerKey); fallbackKey != "" && fallbackKey != secretKey {
		fallbackSum := sha512.Sum512([]byte(notif.OrderID + notif.StatusCode + notif.GrossAmount + fallbackKey))
		fallbackExpected := hex.EncodeToString(fallbackSum[:])
		if subtle.ConstantTimeCompare([]byte(fallbackExpected), []byte(provided)) == 1 {
			return true
		}
	}

	return false
}
