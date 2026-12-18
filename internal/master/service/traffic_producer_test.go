package service

import (
	"context"
	"hyperrelay/internal/master/model"
	"strings"
	"testing"
	"time"
)

func TestRF07ProducerRegistrationSupportsMultiNodeIndependentStreams(t *testing.T) {
	db := trafficTestDB(t)
	if e := db.AutoMigrate(&model.KV{}); e != nil {
		t.Fatal(e)
	}
	streamA := testTrafficStream
	streamB := strings.Repeat("b", 32)
	owner, through, e := bindTrafficProducer(900, streamA)
	if e != nil || len(owner) != 32 || through != 0 {
		t.Fatal(owner, through, e)
	}
	ownerB, throughB, e := bindTrafficProducer(900, streamB)
	if e != nil || ownerB != owner || throughB != 0 {
		t.Fatalf("second physical node in same group failed to bind: owner=%q through=%d err=%v", ownerB, throughB, e)
	}
	var count int64
	db.Model(&model.TrafficStream{}).Where("device_group_id = ?", 900).Count(&count)
	if count != 2 {
		t.Fatalf("expected 2 independent streams for group 900, got %d", count)
	}
	// Stream A reports 8 bytes (seq 1); Stream B reports 12 bytes (seq 1) independently.
	if _, e := AcceptTrafficBatch(900, streamA, trafficReport(1, 8)); e != nil {
		t.Fatal(e)
	}
	reportB := trafficReport(1, 12)
	reportB.Stream = streamB
	if _, e := AcceptTrafficBatch(900, streamB, reportB); e != nil {
		t.Fatal(e)
	}
	NewTrafficAggregator(time.Second).Flush()
	nextA, throughA, e := bindTrafficProducer(900, streamA)
	if e != nil || nextA != owner || throughA != 1 {
		t.Fatalf("stream A watermark mismatch: owner=%q through=%d err=%v", nextA, throughA, e)
	}
	nextB, throughB, e := bindTrafficProducer(900, streamB)
	if e != nil || nextB != owner || throughB != 1 {
		t.Fatalf("stream B watermark mismatch: owner=%q through=%d err=%v", nextB, throughB, e)
	}
	var rule model.ForwardRule
	db.First(&rule, 900)
	if rule.TrafficUsed != 20 {
		t.Fatalf("expected aggregated multi-node traffic 20, got %d", rule.TrafficUsed)
	}
	other, _, e := bindTrafficProducer(901, strings.Repeat("c", 32))
	if e != nil || other != owner {
		t.Fatal("same Master did not retain database identity", e)
	}
}

func TestResetTokenReclaimsIdleStreamsAndPreservesSameHostJournal(t *testing.T) {
	db := trafficTestDB(t)
	if e := db.AutoMigrate(&model.KV{}); e != nil {
		t.Fatal(e)
	}
	owner, through, e := bindTrafficProducer(900, testTrafficStream)
	if e != nil || len(owner) != 32 || through != 0 {
		t.Fatal(owner, through, e)
	}
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 8)); e != nil {
		t.Fatal(e)
	}
	NewTrafficAggregator(time.Second).Flush()

	// Resetting token preserves existing stream if same host reconnects.
	svc := &deviceGroupService{}
	if _, err := svc.ResetToken(context.Background(), nil, 900); err != nil {
		t.Fatal(err)
	}
	sameOwner, sameThrough, e := bindTrafficProducer(900, testTrafficStream)
	if e != nil || sameOwner != owner || sameThrough != 1 {
		t.Fatalf("same journal after ResetToken lost through: owner=%q through=%d err=%v", sameOwner, sameThrough, e)
	}

	// Resetting token again and binding a fresh stream reclaims idle old streams.
	if _, err := svc.ResetToken(context.Background(), nil, 900); err != nil {
		t.Fatal(err)
	}
	newStream := strings.Repeat("d", 32)
	nextOwner, nextThrough, e := bindTrafficProducer(900, newStream)
	if e != nil || nextOwner != owner || nextThrough != 0 {
		t.Fatalf("rebind after ResetToken failed: owner=%q through=%d err=%v", nextOwner, nextThrough, e)
	}
	var count int64
	db.Model(&model.TrafficStream{}).Where("device_group_id = ?", 900).Count(&count)
	if count != 1 {
		t.Fatalf("expected old idle stream reclaimed after ResetToken, got %d streams", count)
	}
}
