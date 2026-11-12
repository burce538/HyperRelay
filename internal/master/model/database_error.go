package model

import (
	"context"
	"database/sql"
	"errors"

	"gorm.io/gorm"
)

// DatabaseErrorKind deliberately returns only fixed labels. Driver messages
// may contain credentials or user-provided values and must not be logged.
func DatabaseErrorKind(err error) string {
	if err == nil {
		return "none"
	}
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "not_found"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, sql.ErrConnDone), errors.Is(err, sql.ErrTxDone):
		return "connection_closed"
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		switch coded.Code() & 255 {
		case 5:
			return "sqlite_busy"
		case 6:
			return "sqlite_locked"
		case 8:
			return "sqlite_readonly"
		case 10:
			return "sqlite_io"
		case 11:
			return "sqlite_corrupt"
		case 13:
			return "sqlite_full"
		case 14:
			return "sqlite_cannot_open"
		case 19:
			return "constraint"
		}
	}
	return "unknown"
}
