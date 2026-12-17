package controllers_test

import (
	"testing"

	"github.com/Zyrexnn/SymphoniaTic-be/models"
)

func TestPromotion_CalculateDiscount(t *testing.T) {
	t.Run("Menghitung diskon persentase dengan dan tanpa batas maksimal", func(t *testing.T) {
		promo := models.Promotion{
			Code:         "SYMPHONIA10",
			DiscountType: "PERCENTAGE",
			DiscountVal:  10,
			MaxDiscount:  50000,
		}
		if got := promo.CalculateDiscount(400000); got != 40000 {
			t.Fatalf("expected discount 40000, got %v", got)
		}
		if got := promo.CalculateDiscount(1000000); got != 50000 {
			t.Fatalf("expected capped discount 50000, got %v", got)
		}
	})

	t.Run("Menghitung diskon nominal tetap dan membatasi tidak melebihi subtotal", func(t *testing.T) {
		promo := models.Promotion{
			Code:         "HARMONY50K",
			DiscountType: "FIXED",
			DiscountVal:  50000,
		}
		if got := promo.CalculateDiscount(250000); got != 50000 {
			t.Fatalf("expected fixed discount 50000, got %v", got)
		}
		if got := promo.CalculateDiscount(30000); got != 30000 {
			t.Fatalf("expected discount capped to subtotal 30000, got %v", got)
		}
	})
}

func TestPromotion_CalculateDiscount_RoundsToWholeRupiah(t *testing.T) {
	cases := []struct {
		name     string
		promo    models.Promotion
		subtotal float64
		want     float64
	}{
		{
			name:     "PERCENTAGE 12.5 pada 350000 menghasilkan 43750",
			promo:    models.Promotion{DiscountType: "PERCENTAGE", DiscountVal: 12.5},
			subtotal: 350000,
			want:     43750,
		},
		{
			name:     "PERCENTAGE 15 pada 333333 dibulatkan menjadi 50000",
			promo:    models.Promotion{DiscountType: "PERCENTAGE", DiscountVal: 15},
			subtotal: 333333,
			want:     50000,
		},
		{
			name:     "PERCENTAGE 10 dengan MaxDiscount 50000 pada 600000",
			promo:    models.Promotion{DiscountType: "PERCENTAGE", DiscountVal: 10, MaxDiscount: 50000},
			subtotal: 600000,
			want:     50000,
		},
		{
			name:     "FIXED 25000 pada 20000 tidak melebihi subtotal",
			promo:    models.Promotion{DiscountType: "FIXED", DiscountVal: 25000},
			subtotal: 20000,
			want:     20000,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.promo.CalculateDiscount(tc.subtotal); got != tc.want {
				t.Fatalf("CalculateDiscount(%.2f) = %v, ekspektasi %v", tc.subtotal, got, tc.want)
			}
		})
	}
}
