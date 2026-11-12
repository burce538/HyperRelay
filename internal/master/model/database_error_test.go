package model

import (
	"context"
	"fmt"
	"testing"
)

type sensitiveCodedError struct{ code int }

func (e sensitiveCodedError) Error() string { return "secret-driver-value" }
func (e sensitiveCodedError) Code() int     { return e.code }
func TestDatabaseErrorKindsNeverExposeDriverValues(t *testing.T) {
	for _, test := range []struct {
		code int
		kind string
	}{{5, "sqlite_busy"}, {517, "sqlite_busy"}, {6, "sqlite_locked"}, {19, "constraint"}, {10, "sqlite_io"}, {999, "unknown"}} {
		if got := DatabaseErrorKind(fmt.Errorf("wrapped: %w", sensitiveCodedError{test.code})); got != test.kind {
			t.Fatal(got, test)
		}
	}
	if DatabaseErrorKind(context.DeadlineExceeded) != "timeout" || DatabaseErrorKind(context.Canceled) != "canceled" {
		t.Fatal("context classification missing")
	}
}
