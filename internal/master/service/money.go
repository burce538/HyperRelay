package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrInvalidMoney 表示传入的金额或数值格式无法被解析为有效金额
	ErrInvalidMoney = errors.New("invalid money amount")
)

// MoneyCents 将格式化金额文本 (如 "12.34"、"10"、"0.5") 转换为分 (int64) 进行精确整型计算，杜绝浮点精度丢失
func MoneyCents(value string) (int64, error) {
	val := strings.TrimSpace(value)
	if val == "" {
		return 0, ErrInvalidMoney
	}

	negative := false
	if strings.HasPrefix(val, "-") {
		negative = true
		val = strings.TrimSpace(val[1:])
	}

	whole, fraction, hasDot := strings.Cut(val, ".")
	if whole == "" && !hasDot {
		return 0, ErrInvalidMoney
	}
	if whole == "" && hasDot {
		whole = "0"
	}
	if len(fraction) > 2 {
		return 0, ErrInvalidMoney
	}

	for _, digit := range whole + fraction {
		if digit < '0' || digit > '9' {
			return 0, ErrInvalidMoney
		}
	}

	paddedFraction := fraction + strings.Repeat("0", 2-len(fraction))
	cents, err := strconv.ParseInt(whole+paddedFraction, 10, 64)
	if err != nil {
		return 0, ErrInvalidMoney
	}

	if negative {
		cents = -cents
	}
	return cents, nil
}

// FormatMoney 将分 (int64) 格式化为标准双精度小数金额文本 (如 1234 -> "12.34", 5 -> "0.05", -1234 -> "-12.34")
func FormatMoney(cents int64) string {
	if cents < 0 {
		abs := -cents
		return fmt.Sprintf("-%d.%02d", abs/100, abs%100)
	}
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// ParseDecimalString 将任意数值类型格式化为标准两位小数字符串 (如 "12.34")
func ParseDecimalString(v interface{}) string {
	if v == nil {
		return "0.00"
	}

	switch val := v.(type) {
	case float64:
		return fmt.Sprintf("%.2f", val)
	case float32:
		return fmt.Sprintf("%.2f", float64(val))
	case int:
		return fmt.Sprintf("%.2f", float64(val))
	case int64:
		return fmt.Sprintf("%.2f", float64(val))
	case int32:
		return fmt.Sprintf("%.2f", float64(val))
	case uint:
		return fmt.Sprintf("%.2f", float64(val))
	case uint64:
		return fmt.Sprintf("%.2f", float64(val))
	case json.Number:
		if f, err := val.Float64(); err == nil {
			return fmt.Sprintf("%.2f", f)
		}
		return val.String()
	case string:
		val = strings.TrimSpace(val)
		if val == "" {
			return "0.00"
		}
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return fmt.Sprintf("%.2f", f)
		}
		return val
	default:
		return "0.00"
	}
}
