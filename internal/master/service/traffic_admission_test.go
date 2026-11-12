package service

import (
	"errors"
	"fmt"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/storage"
	"testing"
	"time"
)

func TestRF07MasterReceiptSeparatesDurableReceptionAndApplication(t *testing.T) {
	db := trafficTestDB(t)
	a, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 8))
	if e != nil || a.Receipt != "received" || a.AppliedThrough != 0 {
		t.Fatal(a, e)
	}
	var r model.ForwardRule
	db.First(&r, 900)
	if r.TrafficUsed != 0 {
		t.Fatal("received receipt implied balance application")
	}
	NewTrafficAggregator(time.Second).Flush()
	a, e = AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 8))
	if e != nil || a.Receipt != "applied" || a.AppliedThrough != 1 {
		t.Fatal(a, e)
	}
	if _, e = AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 9)); e == nil {
		t.Fatal("retained identity conflict accepted")
	}
}
func TestRF07MasterCapacityRejectsNewButAcknowledgesExisting(t *testing.T) {
	db := trafficTestDB(t)
	old := trafficAdmissionLimits
	trafficAdmissionLimits = trafficLimits{streams: 4, groupStreams: 2, pending: 2, groupPending: 2, receipts: 2}
	t.Cleanup(func() { trafficAdmissionLimits = old })
	for seq := uint64(1); seq <= 2; seq++ {
		if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(seq, 1)); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(3, 1)); e == nil {
		t.Fatal("pending budget bypassed")
	}
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 1)); e != nil {
		t.Fatal("existing durable receipt blocked by capacity", e)
	}
	NewTrafficAggregator(time.Second).Flush()
	for i := 1; i <= 2; i++ {
		report := trafficReport(1, 1)
		report.Stream = fmt.Sprintf("%032x", i)
		_, e := AcceptTrafficBatch(900, report.Stream, report)
		if (i == 1 && e != nil) || (i == 2 && e == nil) {
			t.Fatal("stream admission incorrect", e)
		}
	}
	var streams int64
	db.Model(&model.TrafficStream{}).Count(&streams)
	if streams != 2 {
		t.Fatal("rejected stream row persisted")
	}
}
func TestRF07MasterSpaceFailureStillAllowsDurableReplayAndDrain(t *testing.T) {
	trafficTestDB(t)
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 1)); e != nil {
		t.Fatal(e)
	}
	old := masterSpaceProbe
	masterSpaceProbe = func(string) (storage.Space, error) { return storage.Space{}, errors.New("controlled space failure") }
	masterStorageCache.Lock()
	masterStorageCache.at = time.Time{}
	masterStorageCache.Unlock()
	t.Cleanup(func() {
		masterSpaceProbe = old
		masterStorageCache.Lock()
		masterStorageCache.at = time.Time{}
		masterStorageCache.Unlock()
	})
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(2, 1)); e == nil {
		t.Fatal("new receipt bypassed unhealthy storage")
	}
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 1)); e != nil {
		t.Fatal("durable replay blocked", e)
	}
	NewTrafficAggregator(time.Second).Flush()
	if a, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 1)); e != nil || a.Receipt != "applied" {
		t.Fatal("drain under protection failed", e)
	}
}
func TestRF07HistoryRetainsWatermarkAndBoundsReceiptPayloads(t *testing.T) {
	db := trafficTestDB(t)
	old := trafficAdmissionLimits
	trafficAdmissionLimits.receipts = 4
	t.Cleanup(func() { trafficAdmissionLimits = old })
	for seq := uint64(1); seq <= 80; seq++ {
		if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(seq, 1)); e != nil {
			t.Fatal(e)
		}
		NewTrafficAggregator(time.Second).Flush()
	}
	var count int64
	db.Model(&model.TrafficInbox{}).Count(&count)
	if count > 4 {
		t.Fatal("global receipt budget not compacted", count)
	}
	var large int64
	db.Model(&model.TrafficInbox{}).Where("applied = ? AND entries != ?", true, "").Count(&large)
	if large != 0 {
		t.Fatal("applied payload retained")
	}
	// An older digest outside the audit window is no longer comparable, but
	// its sequence remains finalized and can never be charged a second time.
	if a, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 999)); e != nil || a.Receipt != "applied" {
		t.Fatal(a, e)
	}
	NewTrafficAggregator(time.Second).Flush()
	var r model.ForwardRule
	db.First(&r, 900)
	if r.TrafficUsed != 80 {
		t.Fatal("ancient replay recharged", r.TrafficUsed)
	}
	var s model.TrafficStream
	db.First(&s)
	if s.Through != 80 {
		t.Fatal("dedupe watermark lost")
	}
}
