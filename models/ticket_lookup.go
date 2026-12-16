package models

import "time"

type TicketLookupResponse struct {
	ID                string       `json:"id"`
	OrderCode         string       `json:"orderCode"`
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
	UserName          string       `json:"userName"`
	QRCode            string       `json:"qrCode"`
	SeatNumbers       string       `json:"seatNumbers"`
	AttendeeNames     string       `json:"attendeeNames,omitempty"`
	CheckedInSeats    string       `json:"checkedInSeats,omitempty"`
	CheckedInAt       *time.Time   `json:"checkedInAt,omitempty"`
	CheckedInSeat     string       `json:"checkedInSeat,omitempty"`
	CheckedInAttendee string       `json:"checkedInAttendee,omitempty"`
	Tickets           []TicketItem `json:"tickets,omitempty"`
	Status            string       `json:"status"`
	PaymentExpiredAt  *time.Time   `json:"paymentExpiredAt,omitempty"`
	CreatedAt         time.Time    `json:"createdAt"`
}

func NewTicketLookupResponse(order *OrderRecord) *TicketLookupResponse {
	if order == nil {
		return nil
	}
	return &TicketLookupResponse{
		ID:                order.ID,
		OrderCode:         order.OrderCode,
		EventID:           order.EventID,
		EventStatus:       order.EventStatus,
		EventTitle:        order.EventTitle,
		Artist:            order.Artist,
		Venue:             order.Venue,
		Date:              order.Date,
		OpenGate:          order.OpenGate,
		EventTime:         order.EventTime,
		VenueAddress:      order.VenueAddress,
		CategoryName:      order.CategoryName,
		Quantity:          order.Quantity,
		UserName:          order.UserName,
		QRCode:            order.QRCode,
		SeatNumbers:       order.SeatNumbers,
		AttendeeNames:     order.AttendeeNames,
		CheckedInSeats:    order.CheckedInSeats,
		CheckedInAt:       order.CheckedInAt,
		CheckedInSeat:     order.CheckedInSeat,
		CheckedInAttendee: order.CheckedInAttendee,
		Tickets:           order.Tickets,
		Status:            order.Status,
		PaymentExpiredAt:  order.PaymentExpiredAt,
		CreatedAt:         order.CreatedAt,
	}
}
