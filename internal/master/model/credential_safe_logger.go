package model

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"io"
	"log"
	"time"
)

// Debug SQL must not expand tokens/passwords. Driver error messages can also
// echo values (e.g. duplicate-key errors), so diagnostics retain a safe category.
type credentialSafeLogger struct{ base logger.Interface }

func databaseLogger(debug bool, writer io.Writer) logger.Interface {
	level := logger.Silent
	if debug {
		level = logger.Info
	}
	return credentialSafeLogger{logger.New(log.New(writer, "", log.LstdFlags), logger.Config{LogLevel: level, ParameterizedQueries: true, IgnoreRecordNotFoundError: true, SlowThreshold: 200 * time.Millisecond})}
}
func (l credentialSafeLogger) LogMode(level logger.LogLevel) logger.Interface {
	return credentialSafeLogger{l.base.LogMode(level)}
}
func (l credentialSafeLogger) ParamsFilter(_ context.Context, sql string, _ ...interface{}) (string, []interface{}) {
	return sql, nil
}
func (l credentialSafeLogger) Info(ctx context.Context, _ string, _ ...interface{}) {
	l.base.Info(ctx, "database informational event")
}
func (l credentialSafeLogger) Warn(ctx context.Context, _ string, _ ...interface{}) {
	l.base.Warn(ctx, "database warning")
}
func (l credentialSafeLogger) Error(ctx context.Context, _ string, _ ...interface{}) {
	l.base.Error(ctx, "database operation failed")
}
func (l credentialSafeLogger) Trace(ctx context.Context, begin time.Time, sql func() (string, int64), err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		err = errors.New("database operation failed (" + DatabaseErrorKind(err) + ")")
	}
	l.base.Trace(ctx, begin, sql, err)
}
