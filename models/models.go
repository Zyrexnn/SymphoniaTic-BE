package models

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

type TicketCategory struct {
	ID             string    `json:"id"`
	EventID        string    `json:"eventId"`
	Name           string    `json:"name"`
	Price          float64   `json:"price"`
	Quota          int       `json:"quota"`
	RemainingQuota int       `json:"remainingQuota"`
	CreatedAt      time.Time `json:"createdAt"`
}

type RundownItem struct {
	Time     string `json:"time"`
	Activity string `json:"activity"`
}

type EventItem struct {
	ID                 string           `json:"id"`
	Title              string           `json:"title"`
	Artist             string           `json:"artist"`
	Venue              string           `json:"venue"`
	Date               string           `json:"date"`
	Time               string           `json:"time"`
	Category           string           `json:"category"`
	CategoryBadgeColor string           `json:"categoryBadgeColor"`
	Image              string           `json:"image"`
	AudioURL           string           `json:"audioUrl"`
	Conductor          string           `json:"conductor"`
	OpenGate           string           `json:"openGate"`
	Address            string           `json:"address"`
	Organizer          string           `json:"organizer"`
	Subtitle           string           `json:"subtitle"`
	Description        string           `json:"description"`
	IsClosed           bool             `json:"isClosed"`
	Status             string           `json:"status"`
	CancellationReason string           `json:"cancellationReason,omitempty"`
	RescheduleReason   string           `json:"rescheduleReason,omitempty"`
	OriginalDate       string           `json:"originalDate,omitempty"`
	OriginalTime       string           `json:"originalTime,omitempty"`
	StatusUpdatedAt    *time.Time       `json:"statusUpdatedAt,omitempty"`
	EventDateTime      *time.Time       `json:"eventDateTime,omitempty"`
	SalesEndAt         *time.Time       `json:"salesEndAt,omitempty"`
	Rundown            []RundownItem    `json:"rundown"`
	Categories         []TicketCategory `json:"categories"`
}

// IsSalesOpen menentukan apakah pembelian tiket masih dibuka berdasarkan status, override manual, dan batas waktu penjualan.
func (e *EventItem) IsSalesOpen(now time.Time) bool {
	if e.Status == "CANCELLED" || e.Status == "COMPLETED" {
		return false
	}
	if e.IsClosed {
		return false
	}
	if e.SalesEndAt != nil && !e.SalesEndAt.IsZero() {
		return now.Before(*e.SalesEndAt)
	}
	if e.EventDateTime != nil && !e.EventDateTime.IsZero() {
		return now.Before(*e.EventDateTime)
	}
	return true
}

type SeatItem struct {
	ID         string `json:"id"`
	EventID    string `json:"eventId"`
	CategoryID string `json:"categoryId"`
	SeatCode   string `json:"seatCode"`
	RowLabel   string `json:"rowLabel"`
	SeatNumber int    `json:"seatNumber"`
	OrderID    string `json:"orderId,omitempty"`
	Status     string `json:"status"`
}

type TicketItem struct {
	SeatCode     string `json:"seatCode"`
	AttendeeName string `json:"attendeeName"`
	QRCode       string `json:"qrCode"`
	Status       string `json:"status"`
}

type CreateOrderRequest struct {
	EventID              string   `json:"eventId"`
	TicketCategoryID     string   `json:"ticketCategoryId"`
	Quantity             int      `json:"quantity"`
	UserName             string   `json:"userName"`
	UserEmail            string   `json:"userEmail"`
	PromoCode            string   `json:"promoCode,omitempty"`
	SeatNumbers          []string `json:"seatNumbers,omitempty"`
	AttendeeNames        []string `json:"attendeeNames,omitempty"`
	PaymentMethod        string   `json:"paymentMethod"`
	PaymentAccount       string   `json:"paymentAccount,omitempty"`
	PaymentAccountHolder string   `json:"paymentAccountHolder,omitempty"`
}

const (
	PaymentMethodMidtransSnap = "MIDTRANS_SNAP"
	PaymentMethodFree         = "FREE"
)

func ResolveInitialPaymentMethod(totalPrice float64) string {
	if totalPrice <= 0 {
		return PaymentMethodFree
	}
	return PaymentMethodMidtransSnap
}

func IsEWalletPaymentMethod(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "GOPAY", "OVO", "DANA", "SHOPEEPAY":
		return true
	default:
		return false
	}
}

func FormatPaymentMethodLabel(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "BCA_VA":
		return "BCA Virtual Account"
	case "MANDIRI_VA":
		return "Mandiri Virtual Account"
	case "BNI_VA":
		return "BNI Virtual Account"
	case "BRI_VA":
		return "BRI Virtual Account"
	case "PERMATA_VA":
		return "Permata Virtual Account"
	case "CIMB_VA":
		return "CIMB Niaga Virtual Account"
	case "BANK_TRANSFER":
		return "Virtual Account"
	case "GOPAY":
		return "GoPay"
	case "OVO":
		return "OVO"
	case "DANA":
		return "DANA"
	case "QRIS":
		return "QRIS"
	case "CREDIT_CARD":
		return "Kartu Kredit / Debit"
	case "SHOPEEPAY":
		return "ShopeePay"
	case "CSTORE":
		return "Alfamart / Indomaret"
	case "AKULAKU":
		return "Akulaku PayLater"
	case "FREE":
		return "Gratis (Promo)"
	case "MIDTRANS_SNAP":
		return "Midtrans Snap"
	case "SANDBOX_PAYMENT", "":
		return "Simulasi Pembayaran"
	default:
		return strings.TrimSpace(method)
	}
}

func MapMidtransPaymentMethod(paymentType string, bank string, fallbackMethod string) string {
	normalizedType := strings.ToLower(strings.TrimSpace(paymentType))
	normalizedBank := strings.ToLower(strings.TrimSpace(bank))

	switch normalizedType {
	case "bank_transfer":
		switch normalizedBank {
		case "bca":
			return "BCA_VA"
		case "bni":
			return "BNI_VA"
		case "bri":
			return "BRI_VA"
		case "mandiri":
			return "MANDIRI_VA"
		default:
			if normalizedBank != "" {
				return strings.ToUpper(normalizedBank) + "_VA"
			}
		}
	case "echannel":
		return "MANDIRI_VA"
	case "gopay":
		return "GOPAY"
	case "qris":
		return "QRIS"
	case "dana":
		return "DANA"
	case "ovo":
		return "OVO"
	case "credit_card":
		return "CREDIT_CARD"
	case "shopeepay":
		return "SHOPEEPAY"
	case "cstore":
		return "CSTORE"
	case "akulaku":
		return "AKULAKU"
	}

	if normalizedType != "" {
		return strings.ToUpper(normalizedType)
	}
	if fallback := strings.ToUpper(strings.TrimSpace(fallbackMethod)); fallback != "" {
		return fallback
	}
	return PaymentMethodMidtransSnap
}

func DefaultBankNameFromPaymentMethod(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "BCA_VA":
		return "Bank BCA"
	case "MANDIRI_VA":
		return "Bank Mandiri"
	case "BNI_VA":
		return "Bank BNI"
	case "BRI_VA":
		return "Bank BRI"
	case "PERMATA_VA":
		return "Bank Permata"
	case "CIMB_VA":
		return "Bank CIMB Niaga"
	case "GOPAY":
		return "GoPay"
	case "OVO":
		return "OVO"
	case "DANA":
		return "DANA"
	case "SHOPEEPAY":
		return "ShopeePay"
	default:
		return ""
	}
}

func NormalizeRefundAccountNumber(raw string, eWallet bool) (string, error) {
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
			continue
		}
		if r == ' ' || r == '\t' || r == '-' {
			continue
		}
		if eWallet {
			return "", fmt.Errorf("Nomor e-wallet hanya boleh berisi angka")
		}
		return "", fmt.Errorf("Nomor rekening hanya boleh berisi angka")
	}
	clean := digits.String()
	if eWallet {
		if len(clean) < 9 || len(clean) > 15 {
			return "", fmt.Errorf("Nomor e-wallet harus 9 sampai 15 digit angka")
		}
		return clean, nil
	}
	if len(clean) < 5 || len(clean) > 20 {
		return "", fmt.Errorf("Nomor rekening harus 5 sampai 20 digit angka")
	}
	return clean, nil
}

type OrderRecord struct {
	ID                string       `json:"id"`
	OrderCode         string       `json:"orderCode"`
	UserID            string       `json:"userId,omitempty"`
	EventID           string       `json:"eventId"`
	EventStatus       string       `json:"eventStatus,omitempty"`
	EventTitle        string       `json:"eventTitle"`
	Artist            string       `json:"artist"`
	Venue             string       `json:"venue"`
	Date              string       `json:"date"`
	OpenGate          string       `json:"openGate,omitempty"`
	EventTime         string       `json:"eventTime,omitempty"`
	VenueAddress      string       `json:"venueAddress,omitempty"`
	CategoryName      string       `json:"categoryName"`
	Quantity          int          `json:"quantity"`
	TotalPrice        float64      `json:"totalPrice"`
	PromoCode         string       `json:"promoCode,omitempty"`
	DiscountAmount    float64      `json:"discountAmount,omitempty"`
	UserName          string       `json:"userName"`
	UserEmail         string       `json:"userEmail"`
	QRCode            string       `json:"qrCode"`
	SeatNumbers       string       `json:"seatNumbers"`
	AttendeeNames     string       `json:"attendeeNames,omitempty"`
	CheckedInSeats    string       `json:"checkedInSeats,omitempty"`
	CheckedInAt       *time.Time   `json:"checkedInAt,omitempty"`
	CheckedInSeat     string       `json:"checkedInSeat,omitempty"`
	CheckedInAttendee string       `json:"checkedInAttendee,omitempty"`
	Tickets           []TicketItem `json:"tickets,omitempty"`
	Status               string       `json:"status"`
	PaymentMethod         string       `json:"paymentMethod"`
	PaymentAccount        string       `json:"paymentAccount,omitempty"`
	PaymentAccountHolder  string       `json:"paymentAccountHolder,omitempty"`
	SnapToken             string       `json:"snapToken,omitempty"`
	SnapRedirectURL       string       `json:"snapRedirectUrl,omitempty"`
	MidtransTransactionID string       `json:"midtransTransactionId,omitempty"`
	MidtransPaymentType   string       `json:"midtransPaymentType,omitempty"`
	PaymentStatus         string       `json:"paymentStatus,omitempty"`
	PaidAt                *time.Time   `json:"paidAt,omitempty"`
	PaymentExpiredAt      *time.Time   `json:"paymentExpiredAt,omitempty"`
	CreatedAt             time.Time    `json:"createdAt"`
}

type APIResponse struct {
	Success bool        `json:"success"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
}

type AdminLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type AdminUser struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	Name         string    `json:"name"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	IsActive     bool      `json:"isActive"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type CreateStaffRequest struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
	IsActive *bool  `json:"isActive,omitempty"`
}

type UpdateStaffRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type ResetStaffPasswordRequest struct {
	NewPassword string `json:"newPassword"`
}

type AuditLog struct {
	ID             string    `json:"id"`
	ActorID        string    `json:"actorId"`
	ActorName      string    `json:"actorName"`
	ActorRole      string    `json:"actorRole"`
	Action         string    `json:"action"`
	TargetResource string    `json:"targetResource"`
	Details        string    `json:"details"`
	IPAddress      string    `json:"ipAddress"`
	Category       string    `json:"category"`
	Severity       string    `json:"severity"`
	StatusCode     int       `json:"statusCode"`
	UserAgent      string    `json:"userAgent"`
	CreatedAt      time.Time `json:"createdAt"`
}

type AuditLogFilter struct {
	Action    string
	Category  string
	Severity  string
	ActorRole string
	IPAddress string
	Search    string
	From      *time.Time
	To        *time.Time
	Page      int
	Limit     int
}

type AuditLogPage struct {
	Items []AuditLog `json:"items"`
	Total int        `json:"total"`
	Page  int        `json:"page"`
	Limit int        `json:"limit"`
}

type BlockedIP struct {
	ID        string     `json:"id"`
	IPAddress string     `json:"ipAddress"`
	Reason    string     `json:"reason"`
	BlockedBy string     `json:"blockedBy"`
	IsAuto    bool       `json:"isAuto"`
	IsActive  bool       `json:"isActive"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

type BlockIPRequest struct {
	IPAddress       string `json:"ipAddress"`
	Reason          string `json:"reason"`
	DurationMinutes int    `json:"durationMinutes"`
}

type CreateCategoryInput struct {
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Quota int     `json:"quota"`
}

type CreateEventRequest struct {
	Title              string                `json:"title"`
	Artist             string                `json:"artist"`
	Venue              string                `json:"venue"`
	Date               string                `json:"date"`
	Time               string                `json:"time"`
	Category           string                `json:"category"`
	CategoryBadgeColor string                `json:"categoryBadgeColor"`
	Image              string                `json:"image"`
	AudioURL           string                `json:"audioUrl"`
	Conductor          string                `json:"conductor"`
	OpenGate           string                `json:"openGate"`
	Address            string                `json:"address"`
	Organizer          string                `json:"organizer"`
	Subtitle           string                `json:"subtitle"`
	Description        string                `json:"description"`
	SalesEndAt         *time.Time            `json:"salesEndAt,omitempty"`
	Rundown            []RundownItem         `json:"rundown"`
	Categories         []CreateCategoryInput `json:"categories"`
}

type UpdateEventRequest struct {
	Title              string        `json:"title"`
	Artist             string        `json:"artist"`
	Venue              string        `json:"venue"`
	Date               string        `json:"date"`
	Time               string        `json:"time"`
	Category           string        `json:"category"`
	CategoryBadgeColor string        `json:"categoryBadgeColor"`
	Image              string        `json:"image"`
	AudioURL           string        `json:"audioUrl"`
	Conductor          string        `json:"conductor"`
	OpenGate           string        `json:"openGate"`
	Address            string        `json:"address"`
	Organizer          string        `json:"organizer"`
	Subtitle           string        `json:"subtitle"`
	Description        string        `json:"description"`
	SalesEndAt         *time.Time    `json:"salesEndAt,omitempty"`
	Rundown            []RundownItem `json:"rundown"`
}

type UpdateTicketCategoryRequest struct {
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Quota int     `json:"quota"`
}

type UpdateOrderStatusRequest struct {
	Status string `json:"status"`
}

type CancelOrderRequest struct {
	Email string `json:"email,omitempty"`
}

type WithdrawRefundRequest struct {
	Email string `json:"email,omitempty"`
}

type UpdateAttendeeNamesRequest struct {
	AttendeeNames []string `json:"attendeeNames"`
}

type CheckInRequest struct {
	Code           string `json:"code"`
	OrderCode      string `json:"orderCode,omitempty"`
	BypassOpenGate bool   `json:"bypassOpenGate,omitempty"`
}

// ─── REFUND MODELS ───

type RequestRefundOTPInput struct {
	OrderCode string `json:"orderCode"`
	UserEmail string `json:"userEmail"`
}

type SubmitRefundInput struct {
	OrderCode                string `json:"orderCode"`
	UserEmail                string `json:"userEmail"`
	OTPCode                  string `json:"otpCode"`
	BankName                 string `json:"bankName"`
	AccountNumber            string `json:"accountNumber"`
	AccountHolder            string `json:"accountHolder"`
	Reason                   string `json:"reason"`
	UseOriginalPaymentMethod bool   `json:"useOriginalPaymentMethod"`
}

type SubmitUserRefundInput struct {
	BankName                 string `json:"bankName"`
	AccountNumber            string `json:"accountNumber"`
	AccountHolder            string `json:"accountHolder"`
	Reason                   string `json:"reason"`
	UseOriginalPaymentMethod bool   `json:"useOriginalPaymentMethod"`
	SaveAsDefault            *bool  `json:"saveAsDefault,omitempty"`
}

type Promotion struct {
	ID             string    `json:"id"`
	Code           string    `json:"code"`
	Description    string    `json:"description"`
	DiscountType   string    `json:"discountType"`
	DiscountVal    float64   `json:"discountValue"`
	MinOrderAmount float64   `json:"minOrderAmount"`
	MaxDiscount    float64   `json:"maxDiscount"`
	IsMemberOnly   bool      `json:"isMemberOnly"`
	IsActive       bool      `json:"isActive"`
	Quota          int       `json:"quota"`
	RemainingQuota int       `json:"remainingQuota"`
	UsedCount      int       `json:"usedCount"`
	ValidFrom      time.Time `json:"validFrom"`
	ValidUntil     time.Time `json:"validUntil"`
	CreatedAt      time.Time `json:"createdAt"`
}

type CreatePromoRequest struct {
	Code           string    `json:"code"`
	Description    string    `json:"description"`
	DiscountType   string    `json:"discountType"`
	DiscountVal    float64   `json:"discountValue"`
	MinOrderAmount float64   `json:"minOrderAmount"`
	MaxDiscount    float64   `json:"maxDiscount"`
	IsMemberOnly   bool      `json:"isMemberOnly"`
	IsActive       bool      `json:"isActive"`
	Quota          int       `json:"quota"`
	ValidFrom      time.Time `json:"validFrom"`
	ValidUntil     time.Time `json:"validUntil"`
}

type UpdatePromoRequest = CreatePromoRequest

func (p *Promotion) CalculateDiscount(subtotal float64) float64 {
	if subtotal <= 0 {
		return 0
	}
	var discount float64
	if strings.EqualFold(p.DiscountType, "PERCENTAGE") {
		discount = subtotal * (p.DiscountVal / 100.0)
		if p.MaxDiscount > 0 && discount > p.MaxDiscount {
			discount = p.MaxDiscount
		}
	} else {
		discount = p.DiscountVal
	}
	// Midtrans hanya menerima gross_amount bulat; selisih pecahan membuat webhook ditolak.
	discount = math.Round(discount)
	if discount > subtotal {
		discount = subtotal
	}
	if discount < 0 {
		return 0
	}
	return discount
}

type ValidatePromoRequest struct {
	PromoCode string  `json:"promoCode"`
	Subtotal  float64 `json:"subtotal"`
}

type ValidatePromoResponse struct {
	Valid          bool    `json:"valid"`
	Code           string  `json:"code"`
	Description    string  `json:"description"`
	DiscountType   string  `json:"discountType"`
	DiscountAmount float64 `json:"discountAmount"`
	FinalTotal     float64 `json:"finalTotal"`
}

type RefundRequestRecord struct {
	ID            string    `json:"id"`
	OrderID       string    `json:"orderId"`
	OrderCode     string    `json:"orderCode"`
	UserEmail     string    `json:"userEmail"`
	BankName      string    `json:"bankName"`
	AccountNumber string    `json:"accountNumber"`
	AccountHolder string    `json:"accountHolder"`
	Reason        string    `json:"reason"`
	RefundAmount  float64   `json:"refundAmount"`
	Status        string    `json:"status"`
	AdminNote     string    `json:"adminNote"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`

	// Joined details for UI/Admin
	EventTitle   string `json:"eventTitle,omitempty"`
	CategoryName string `json:"categoryName,omitempty"`
	Quantity     int    `json:"quantity,omitempty"`
	UserName     string `json:"userName,omitempty"`
}

type UpdateRefundStatusRequest struct {
	Status    string `json:"status"`
	AdminNote string `json:"adminNote"`
}

type CheckRefundStatusRequest struct {
	OrderCode string `json:"orderCode"`
	UserEmail string `json:"userEmail"`
}

// ─── USER & AUTHENTICATION MODELS ───

type UserRecord struct {
	ID                   string    `json:"id"`
	Email                string    `json:"email"`
	Name                 string    `json:"name"`
	Phone                string    `json:"phone,omitempty"`
	Role                 string    `json:"role"`
	IsVerified           bool      `json:"isVerified"`
	EmailPromoOptOut     bool      `json:"emailPromoOptOut"`
	DefaultRefundBank    string    `json:"defaultRefundBank,omitempty"`
	DefaultRefundAccount string    `json:"defaultRefundAccount,omitempty"`
	DefaultRefundHolder  string    `json:"defaultRefundHolder,omitempty"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

type AuthOTPRecord struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	OTPCode   string    `json:"otpCode"`
	Purpose   string    `json:"purpose"`
	Attempts  int       `json:"attempts"`
	IsUsed    bool      `json:"isUsed"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

type RegisterRequestOTPInput struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type RegisterVerifyOTPInput struct {
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	OTPCode  string `json:"otpCode"`
	Password string `json:"password"`
}

type LoginRequestOTPInput struct {
	Email string `json:"email"`
}

type LoginVerifyOTPInput struct {
	Email   string `json:"email"`
	OTPCode string `json:"otpCode"`
}

type PasswordLoginInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type ForgotPasswordRequestOTPInput struct {
	Email string `json:"email"`
}

type ForgotPasswordVerifyOTPInput struct {
	Email   string `json:"email"`
	OTPCode string `json:"otpCode"`
}

type ResetPasswordInput struct {
	ResetToken  string `json:"resetToken"`
	NewPassword string `json:"newPassword"`
}

type AuthResponseData struct {
	Token string     `json:"token"`
	User  UserRecord `json:"user"`
}

type VerifyOTPResponseData struct {
	ResetToken string `json:"resetToken,omitempty"`
	Message    string `json:"message"`
}

type UpdateProfileInput struct {
	Name                 string  `json:"name"`
	Phone                string  `json:"phone"`
	DefaultRefundBank    *string `json:"defaultRefundBank,omitempty"`
	DefaultRefundAccount *string `json:"defaultRefundAccount,omitempty"`
	DefaultRefundHolder  *string `json:"defaultRefundHolder,omitempty"`
	EmailPromoOptOut     *bool   `json:"emailPromoOptOut,omitempty"`
}

type ChangePasswordInput struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

type UserDashboardSummary struct {
	TotalTicketsBought  int `json:"totalTicketsBought"`
	UpcomingEventsCount int `json:"upcomingEventsCount"`
	PastEventsCount     int `json:"pastEventsCount"`
	ActiveRefundsCount  int `json:"activeRefundsCount"`
}
type EventRevenueStat struct {
	EventID     string  `json:"eventId"`
	Title       string  `json:"title"`
	Revenue     float64 `json:"revenue"`
	TicketsSold int     `json:"ticketsSold"`
}

type TimelineStat struct {
	Month   string  `json:"month"`
	Revenue float64 `json:"revenue"`
	Tickets int     `json:"tickets"`
}

type CategoryStat struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

type RecentOrderSummary struct {
	ID         string    `json:"id"`
	OrderCode  string    `json:"orderCode"`
	EventTitle string    `json:"eventTitle"`
	Quantity   int       `json:"quantity"`
	TotalPrice float64   `json:"totalPrice"`
	UserName   string    `json:"userName"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
}

type AdminDashboardMetrics struct {
	TotalRevenue         float64              `json:"totalRevenue"`
	TicketsSold          int                  `json:"ticketsSold"`
	RemainingQuota       int                  `json:"remainingQuota"`
	TotalEvents          int                  `json:"totalEvents"`
	TotalOrders          int                  `json:"totalOrders"`
	EventStats           []EventRevenueStat   `json:"eventStats"`
	RecentOrders         []RecentOrderSummary `json:"recentOrders"`
	RevenueTimeline      []TimelineStat       `json:"revenueTimeline"`
	CategoryDistribution []CategoryStat       `json:"categoryDistribution"`
}

type GateAttendanceSummary struct {
	TotalTicketsIssued int     `json:"totalTicketsIssued"`
	TotalCheckedIn     int     `json:"totalCheckedIn"`
	RemainingCheckIn   int     `json:"remainingCheckIn"`
	CheckInPercentage  float64 `json:"checkInPercentage"`
}

func ParseCommaList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func ResolveAttendeeNames(provided []string, fallbackName string, count int) []string {
	if count <= 0 {
		return nil
	}
	fallback := strings.TrimSpace(fallbackName)
	resolved := make([]string, count)
	for i := 0; i < count; i++ {
		if i < len(provided) && strings.TrimSpace(provided[i]) != "" {
			resolved[i] = strings.TrimSpace(provided[i])
		} else {
			resolved[i] = fallback
		}
	}
	return resolved
}

func EncodeAttendeeNames(names []string) string {
	if len(names) == 0 {
		return ""
	}
	b, err := json.Marshal(names)
	if err != nil {
		return ""
	}
	return string(b)
}

func DecodeAttendeeNames(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var parsed []string
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			return parsed
		}
	}
	return ParseCommaList(trimmed)
}

// BuildOrderTickets menyusun daftar pass per kursi beserta status check-in dan nama pengunjung masing-masing
func BuildOrderTickets(record *OrderRecord) {
	if record == nil {
		return
	}
	seats := ParseCommaList(record.SeatNumbers)
	count := len(seats)
	if count == 0 {
		count = record.Quantity
	}
	if count <= 0 {
		return
	}

	attendees := ResolveAttendeeNames(DecodeAttendeeNames(record.AttendeeNames), record.UserName, count)
	checkedSet := make(map[string]bool)
	for _, s := range ParseCommaList(record.CheckedInSeats) {
		checkedSet[strings.ToUpper(s)] = true
	}

	isAllCheckedIn := strings.ToUpper(strings.TrimSpace(record.Status)) == "CHECKED_IN"
	baseQR := strings.TrimSpace(record.QRCode)
	if baseQR == "" && record.OrderCode != "" {
		baseQR = "QR-" + record.OrderCode
	}

	tickets := make([]TicketItem, 0, count)
	for i := 0; i < count; i++ {
		seatCode := ""
		if i < len(seats) {
			seatCode = seats[i]
		}
		qr := baseQR
		if seatCode != "" && record.OrderCode != "" {
			qr = fmt.Sprintf("QR-%s-%s", record.OrderCode, seatCode)
		}

		itemStatus := record.Status
		if isAllCheckedIn || (seatCode != "" && checkedSet[strings.ToUpper(seatCode)]) {
			itemStatus = "CHECKED_IN"
		}

		tickets = append(tickets, TicketItem{
			SeatCode:     seatCode,
			AttendeeName: attendees[i],
			QRCode:       qr,
			Status:       itemStatus,
		})
	}
	record.Tickets = tickets
}

// ParseSeatCheckins membaca peta JSON stempel waktu check-in per kursi.
func ParseSeatCheckins(raw string) map[string]string {
	result := make(map[string]string)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return result
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
		for k, v := range parsed {
			key := strings.ToUpper(strings.TrimSpace(k))
			if key != "" && strings.TrimSpace(v) != "" {
				result[key] = strings.TrimSpace(v)
			}
		}
	}
	return result
}

// EncodeSeatCheckins menyerialisasi peta stempel waktu check-in per kursi ke JSON.
func EncodeSeatCheckins(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

// ResolveTicketAttendee mengambil nama pemegang kursi tertentu dari metadata tiket pesanan.
func ResolveTicketAttendee(record *OrderRecord, targetSeat string) string {
	if record == nil {
		return ""
	}
	if len(record.Tickets) == 0 {
		BuildOrderTickets(record)
	}
	cleanSeat := strings.ToUpper(strings.TrimSpace(targetSeat))
	if cleanSeat != "" {
		for _, t := range record.Tickets {
			if strings.EqualFold(strings.TrimSpace(t.SeatCode), cleanSeat) && strings.TrimSpace(t.AttendeeName) != "" {
				return strings.TrimSpace(t.AttendeeName)
			}
		}
	}
	return strings.TrimSpace(record.UserName)
}

type CancelEventRequest struct {
	Reason          string `json:"reason"`
	NotifyAttendees bool   `json:"notifyAttendees"`
}

type RescheduleEventRequest struct {
	NewDate         string `json:"newDate"`
	NewTime         string `json:"newTime"`
	NewOpenGate     string `json:"newOpenGate,omitempty"`
	Reason          string `json:"reason"`
	NotifyAttendees bool   `json:"notifyAttendees"`
}

type CreateBroadcastRequest struct {
	TargetScope      string `json:"targetScope"`
	TargetEventID    string `json:"targetEventId,omitempty"`
	TargetCategoryID string `json:"targetCategoryId,omitempty"`
	Category         string `json:"category"`
	Subject          string `json:"subject"`
	Headline         string `json:"headline"`
	BodyText         string `json:"bodyText"`
	CTALabel         string `json:"ctaLabel,omitempty"`
	CTAURL           string `json:"ctaUrl,omitempty"`
	PromoCode        string `json:"promoCode,omitempty"`
}

type EmailBroadcastRecord struct {
	ID               string     `json:"id"`
	TargetScope      string     `json:"targetScope"`
	TargetEventID    string     `json:"targetEventId,omitempty"`
	TargetEventName  string     `json:"targetEventName,omitempty"`
	TargetCategoryID string     `json:"targetCategoryId,omitempty"`
	Category         string     `json:"category"`
	Subject          string     `json:"subject"`
	Headline         string     `json:"headline"`
	BodyText         string     `json:"bodyText"`
	CTALabel         string     `json:"ctaLabel,omitempty"`
	CTAURL           string     `json:"ctaUrl,omitempty"`
	PromoCode        string     `json:"promoCode,omitempty"`
	TotalRecipients  int        `json:"totalRecipients"`
	SentCount        int        `json:"sentCount"`
	FailedCount      int        `json:"failedCount"`
	Status           string     `json:"status"`
	CreatedBy        string     `json:"createdBy"`
	CreatedAt        time.Time  `json:"createdAt"`
	CompletedAt      *time.Time `json:"completedAt,omitempty"`
}

type BroadcastRecipient struct {
	Name             string
	Email            string
	OrderCode        string
	UnsubscribeToken string
}

type BroadcastRecipientRecord struct {
	ID             string     `json:"id"`
	BroadcastID    string     `json:"broadcastId"`
	RecipientName  string     `json:"recipientName"`
	RecipientEmail string     `json:"recipientEmail"`
	OrderCode      string     `json:"orderCode,omitempty"`
	Status         string     `json:"status"`
	ErrorMessage   string     `json:"errorMessage,omitempty"`
	SentAt         *time.Time `json:"sentAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

type BatchRefundResult struct {
	EventID           string  `json:"eventId"`
	ProcessedCount    int     `json:"processedCount"`
	SkippedCount      int     `json:"skippedCount"`
	TotalRefundAmount float64 `json:"totalRefundAmount"`
}

