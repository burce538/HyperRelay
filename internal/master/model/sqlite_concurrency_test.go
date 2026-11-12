package model

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestSQLiteConcurrentReadModifyWritePreservesBothUpdates(t *testing.T) {
	old := DB
	db, e := InitDB(filepath.Join(t.TempDir(), "concurrency.db"), false)
	if e != nil {
		t.Fatal(e)
	}
	sqlDB, _ := db.DB()
	defer func() { sqlDB.Close(); DB = old }()
	if e = db.Exec("CREATE TABLE review_counter (id INTEGER PRIMARY KEY, value INTEGER NOT NULL)").Error; e != nil {
		t.Fatal(e)
	}
	db.Exec("INSERT INTO review_counter VALUES(1,0)")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	aRead, releaseA, bWrote, releaseB := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	aDone, bDone := make(chan error, 1), make(chan error, 1)
	read := func(tx *gorm.DB) error {
		var value int
		return tx.Raw("SELECT value FROM review_counter WHERE id=1").Scan(&value).Error
	}
	write := func(tx *gorm.DB) error { return tx.Exec("UPDATE review_counter SET value=value+1 WHERE id=1").Error }
	go func() {
		aDone <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if e := read(tx); e != nil {
				return e
			}
			close(aRead)
			select {
			case <-releaseA:
			case <-ctx.Done():
				return ctx.Err()
			}
			return write(tx)
		})
	}()
	select {
	case <-aRead:
	case <-ctx.Done():
		t.Fatal("first transaction did not start")
	}
	go func() {
		bDone <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if e := read(tx); e != nil {
				return e
			}
			if e := write(tx); e != nil {
				return e
			}
			close(bWrote)
			select {
			case <-releaseB:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	var ae error
	select {
	case <-bWrote:
		// The old pool lets B reserve a write lock while A holds a read lock.
		// A cannot upgrade that lock, so one business transaction fails.
		close(releaseA)
		ae = <-aDone
		close(releaseB)
	case <-time.After(100 * time.Millisecond):
		// A serialized pool queues B before it starts its transaction.
		close(releaseA)
		close(releaseB)
		ae = <-aDone
	}
	be := <-bDone
	if ae != nil || be != nil {
		var code interface{ Code() int }
		if errors.As(ae, &code) {
			t.Logf("first transaction SQLite code=%d", code.Code())
		}
		t.Fatalf("concurrent accounting-style transactions failed: first=%v second=%v", ae, be)
	}
	var value int
	if e = db.Raw("SELECT value FROM review_counter WHERE id=1").Scan(&value).Error; e != nil || value != 2 {
		t.Fatalf("value=%d err=%v", value, e)
	}
}

func TestSQLiteQueuedQueryCancellationAndSettings(t *testing.T) {
	old := DB
	db, e := InitDB(filepath.Join(t.TempDir(), "queue.db"), false)
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	defer func() { pool.Close(); DB = old }()
	if pool.Stats().MaxOpenConnections != 1 {
		t.Fatal("SQLite pool not bounded")
	}
	var mode string
	var synchronous, busy int
	db.Raw("PRAGMA journal_mode").Scan(&mode)
	db.Raw("PRAGMA synchronous").Scan(&synchronous)
	db.Raw("PRAGMA busy_timeout").Scan(&busy)
	if mode != "delete" || synchronous != 2 || busy != 5000 {
		t.Fatal("default durability/timeout changed", mode, synchronous, busy)
	}
	conn, e := pool.Conn(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var value int
	e = db.WithContext(ctx).Raw("SELECT 1").Scan(&value).Error
	conn.Close()
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("queued read ignored cancellation: %v", e)
	}
	if e = db.Raw("SELECT 1").Scan(&value).Error; e != nil || value != 1 {
		t.Fatal("cancellation poisoned pool", value, e)
	}
}
