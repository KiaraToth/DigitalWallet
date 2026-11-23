package money

import (
	"errors"
	"math/big"
	"strconv"
	"strings"
)

const MaxUnits = 1_000_000_000_000_000

type Currency struct {
	Code     string
	Decimals int
	Rate     *big.Rat
}

var (
	ErrInvalidAmount   = errors.New("the amount must be a positive decimal number, such as 25.50")
	ErrTooManyDecimals = errors.New("the amount has more decimals than the currency allows")
	ErrTooLarge        = errors.New("the amount is too large")
	ErrTooSmall        = errors.New("the amount converts to less than the smallest unit of the other currency")
)

func Parse(text string, c Currency) (int64, error) {
	whole, fraction, hasPoint := strings.Cut(strings.TrimSpace(text), ".")
	if !onlyDigits(whole) || (hasPoint && !onlyDigits(fraction)) {
		return 0, ErrInvalidAmount
	}

	fraction = strings.TrimRight(fraction, "0")
	if len(fraction) > c.Decimals {
		return 0, ErrTooManyDecimals
	}
	fraction += strings.Repeat("0", c.Decimals-len(fraction))

	units, err := strconv.ParseInt(whole+fraction, 10, 64)
	switch {
	case err != nil || units > MaxUnits:
		return 0, ErrTooLarge
	case units == 0:
		return 0, ErrInvalidAmount
	}
	return units, nil
}

func onlyDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, character := range text {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func Format(units int64, c Currency) string {
	sign := ""
	if units < 0 {
		sign, units = "-", -units
	}

	digits := strconv.FormatInt(units, 10)
	if c.Decimals == 0 {
		return sign + digits
	}
	if len(digits) <= c.Decimals {
		digits = strings.Repeat("0", c.Decimals-len(digits)+1) + digits
	}
	point := len(digits) - c.Decimals
	return sign + digits[:point] + "." + digits[point:]
}

func Convert(units int64, from, to Currency) (int64, error) {
	value := new(big.Rat).SetFrac(big.NewInt(units), powerOfTen(from.Decimals))
	value.Mul(value, new(big.Rat).Quo(to.Rate, from.Rate))
	value.Mul(value, new(big.Rat).SetInt(powerOfTen(to.Decimals)))

	converted := roundHalfUp(value)
	switch {
	case !converted.IsInt64() || converted.Int64() > MaxUnits:
		return 0, ErrTooLarge
	case converted.Sign() == 0:
		return 0, ErrTooSmall
	}
	return converted.Int64(), nil
}

func powerOfTen(n int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}

func roundHalfUp(r *big.Rat) *big.Int {
	twiceNumerator := new(big.Int).Mul(r.Num(), big.NewInt(2))
	twiceNumerator.Add(twiceNumerator, r.Denom())
	return twiceNumerator.Quo(twiceNumerator, new(big.Int).Mul(r.Denom(), big.NewInt(2)))
}
