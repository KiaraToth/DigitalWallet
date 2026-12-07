package money

import (
	"errors"
	"math/big"
	"testing"
)

var (
	eur = Currency{Code: "EUR", Decimals: 2, Rate: big.NewRat(1, 1)}
	usd = Currency{Code: "USD", Decimals: 2, Rate: big.NewRat(108, 100)}
	huf = Currency{Code: "HUF", Decimals: 0, Rate: big.NewRat(395, 1)}
)

func TestParse(t *testing.T) {
	tests := []struct {
		text     string
		currency Currency
		want     int64
		wantErr  error
	}{
		{"25", eur, 2500, nil},
		{"25.5", eur, 2550, nil},
		{"25.50", eur, 2550, nil},
		{" 0.01 ", eur, 1, nil},
		{"1500", huf, 1500, nil},
		{"1500.00", huf, 1500, nil},
		{"0.001", eur, 0, ErrTooManyDecimals},
		{"1500.5", huf, 0, ErrTooManyDecimals},
		{"0", eur, 0, ErrInvalidAmount},
		{"0.00", eur, 0, ErrInvalidAmount},
		{"-5", eur, 0, ErrInvalidAmount},
		{"1e3", eur, 0, ErrInvalidAmount},
		{"1,50", eur, 0, ErrInvalidAmount},
		{"+5", eur, 0, ErrInvalidAmount},
		{".5", eur, 0, ErrInvalidAmount},
		{"5.", eur, 0, ErrInvalidAmount},
		{"1.2.3", eur, 0, ErrInvalidAmount},
		{"", eur, 0, ErrInvalidAmount},
		{"99999999999999999", eur, 0, ErrTooLarge},
	}
	for _, test := range tests {
		got, err := Parse(test.text, test.currency)
		if got != test.want || !errors.Is(err, test.wantErr) {
			t.Errorf("Parse(%q, %s) = %d, %v; want %d, %v", test.text, test.currency.Code, got, err, test.want, test.wantErr)
		}
	}
}

func TestFormat(t *testing.T) {
	tests := []struct {
		units    int64
		currency Currency
		want     string
	}{
		{2550, eur, "25.50"},
		{5, eur, "0.05"},
		{0, eur, "0.00"},
		{-120, eur, "-1.20"},
		{1500, huf, "1500"},
	}
	for _, test := range tests {
		if got := Format(test.units, test.currency); got != test.want {
			t.Errorf("Format(%d, %s) = %q, want %q", test.units, test.currency.Code, got, test.want)
		}
	}
}

func TestConvert(t *testing.T) {
	tests := []struct {
		units    int64
		from, to Currency
		want     int64
	}{
		{1000, eur, usd, 1080},
		{1000, eur, huf, 3950},
		{395, huf, eur, 100},
		{108, usd, eur, 100},
		{2, huf, eur, 1},
		{1000, usd, huf, 3657},
		{1000, eur, eur, 1000},
	}
	for _, test := range tests {
		got, err := Convert(test.units, test.from, test.to)
		if got != test.want || err != nil {
			t.Errorf("Convert(%d %s to %s) = %d, %v; want %d", test.units, test.from.Code, test.to.Code, got, err, test.want)
		}
	}
}

func TestConvertRefusesAmountsThatRoundToZero(t *testing.T) {
	if _, err := Convert(1, huf, eur); !errors.Is(err, ErrTooSmall) {
		t.Fatalf("Convert(1 HUF to EUR) error = %v, want %v", err, ErrTooSmall)
	}
}
