package service

import (
	"errors"
	"math/big"
	"strconv"
	"strings"
)

func billingRatio(text string, fallback int64) *big.Rat {
	text = strings.TrimSpace(text)
	if index := strings.IndexAny(text, "eE"); index >= 0 {
		exponent, err := strconv.Atoi(text[index+1:])
		if err != nil || exponent < -64 || exponent > 64 {
			return new(big.Rat).SetInt64(fallback)
		}
	}
	// Limit parser work for a configuration field. Invalid/negative ratios retain
	// the historical default; NaN/Inf cannot enter integer accounting.
	if text != "" && len(text) <= 64 && !strings.Contains(text, "/") {
		if ratio, ok := new(big.Rat).SetString(text); ok && ratio.Sign() >= 0 && ratio.Num().BitLen() <= 256 && ratio.Denom().BitLen() <= 256 {
			return ratio
		}
	}
	return new(big.Rat).SetInt64(fallback)
}

// Fractions persist with the rule in the same transaction as whole-byte usage.
// Thus small reports and process restarts cannot discard fractional charges.
func billableBytes(bytes uint64, inRatio, outRatio, previous string) (uint64, string, error) {
	ratio := new(big.Rat).Add(billingRatio(inRatio, 1), billingRatio(outRatio, 1))
	total := new(big.Rat).Mul(new(big.Rat).SetInt(new(big.Int).SetUint64(bytes)), ratio)
	if previous != "" {
		carry, ok := new(big.Rat).SetString(previous)
		if !ok || carry.Sign() < 0 || carry.Cmp(big.NewRat(1, 1)) >= 0 {
			return 0, "", errors.New("invalid billing remainder")
		}
		total.Add(total, carry)
	}
	whole := new(big.Int).Quo(total.Num(), total.Denom())
	if !whole.IsInt64() {
		return 0, "", errors.New("billable byte count exceeds database range")
	}
	remaining := new(big.Rat).Sub(total, new(big.Rat).SetInt(whole))
	return whole.Uint64(), remaining.RatString(), nil
}
