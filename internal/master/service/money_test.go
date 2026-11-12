package service

import (
	"encoding/json"
	"testing"
)

func TestMoneyCents(t *testing.T) {
	tests := []struct {
		input    string
		expected int64
		hasErr   bool
	}{
		{"12.34", 1234, false},
		{"10", 1000, false},
		{"10.0", 1000, false},
		{"10.00", 1000, false},
		{"0.5", 50, false},
		{"0.05", 5, false},
		{"0", 0, false},
		{"0.00", 0, false},
		{"-12.34", -1234, false},
		{"-0.5", -50, false},
		{"-0.05", -5, false},
		{"   88.88   ", 8888, false},
		{"", 0, true},
		{"   ", 0, true},
		{"abc", 0, true},
		{"12.345", 0, true},
		{"12.3.4", 0, true},
		{"-", 0, true},
		{"12a.34", 0, true},
	}

	for _, tc := range tests {
		cents, err := MoneyCents(tc.input)
		if (err != nil) != tc.hasErr {
			t.Errorf("MoneyCents(%q) unexpected err state: %v, expected err: %v", tc.input, err, tc.hasErr)
			continue
		}
		if !tc.hasErr && cents != tc.expected {
			t.Errorf("MoneyCents(%q) = %d, expected %d", tc.input, cents, tc.expected)
		}
	}
}

func TestFormatMoney(t *testing.T) {
	tests := []struct {
		cents    int64
		expected string
	}{
		{1234, "12.34"},
		{1000, "10.00"},
		{50, "0.50"},
		{5, "0.05"},
		{0, "0.00"},
		{-1234, "-12.34"},
		{-50, "-0.50"},
		{-5, "-0.05"},
	}

	for _, tc := range tests {
		res := FormatMoney(tc.cents)
		if res != tc.expected {
			t.Errorf("FormatMoney(%d) = %q, expected %q", tc.cents, res, tc.expected)
		}
	}
}

func TestParseDecimalString(t *testing.T) {
	tests := []struct {
		input    interface{}
		expected string
	}{
		{nil, "0.00"},
		{float64(12.345), "12.35"},
		{float64(10), "10.00"},
		{float32(5.5), "5.50"},
		{int(10), "10.00"},
		{int64(99), "99.00"},
		{int32(3), "3.00"},
		{uint(8), "8.00"},
		{uint64(100), "100.00"},
		{"0.85", "0.85"},
		{"10", "10.00"},
		{" 12.34 ", "12.34"},
		{"", "0.00"},
		{"   ", "0.00"},
		{"invalid_non_numeric", "invalid_non_numeric"},
		{json.Number("45.67"), "45.67"},
	}

	for _, tc := range tests {
		res := ParseDecimalString(tc.input)
		if res != tc.expected {
			t.Errorf("ParseDecimalString(%v) = %q, expected %q", tc.input, res, tc.expected)
		}
	}
}
