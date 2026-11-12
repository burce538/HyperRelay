package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"hyperrelay/internal/master/model"
)

func TestSQLiteConcurrentTrafficReceiptsFlushAndAuthReads(t *testing.T) {
	db := trafficTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	agg := NewTrafficAggregator(time.Millisecond)
	done, flushed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(flushed)
		for {
			select {
			case <-done:
				return
			default:
				agg.Flush()
				time.Sleep(time.Millisecond)
			}
		}
	}()
	errors := make(chan error, 1300)
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		for seq := uint64(1); seq <= 100; seq++ {
			if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(seq, 8)); e != nil {
				errors <- e
			}
		}
	}()
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for n := 0; n < 150; n++ {
				var u model.User
				if e := db.WithContext(ctx).First(&u, 900).Error; e != nil {
					errors <- e
				}
			}
		}()
	}
	workers.Wait()
	close(done)
	<-flushed
	agg.Flush()
	close(errors)
	for e := range errors {
		t.Error(e)
	}
	var rule model.ForwardRule
	var user model.User
	db.First(&rule, 900)
	db.First(&user, 900)
	if rule.TrafficUsed != 800 || user.TrafficUsed != 400 {
		t.Fatal("concurrent accounting was not exact", rule.TrafficUsed, user.TrafficUsed)
	}
	pool, _ := db.DB()
	if pool.Stats().WaitCount == 0 {
		t.Fatal("test did not exercise queued connections")
	}
}
