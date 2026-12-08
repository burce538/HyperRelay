package service

import (
	"context"
	"hyperrelay/internal/master/model"
	"strings"
	"testing"
	"time"
)

func TestRF07ProducerRegistrationProtectsEmptyReplacementState(t *testing.T) {
	db := trafficTestDB(t)
	if e := db.AutoMigrate(&model.KV{}); e != nil {
		t.Fatal(e)
	}
	owner, through, e := bindTrafficProducer(900, testTrafficStream)
	if e != nil || len(owner) != 32 || through != 0 {
		t.Fatal(owner, through, e)
	}
	if _, _, e := bindTrafficProducer(900, strings.Repeat("b", 32)); e == nil {
		t.Fatal("new empty directory silently replaced known producer")
	}
	var count int64
	db.Model(&model.TrafficStream{}).Count(&count)
	if count != 1 {
		t.Fatal("rejected producer persisted")
	}
	if _, e := AcceptTrafficBatch(900, testTrafficStream, trafficReport(1, 8)); e != nil {
		t.Fatal(e)
	}
	NewTrafficAggregator(time.Second).Flush()
	next, through, e := bindTrafficProducer(900, testTrafficStream)
	if e != nil || next != owner || through != 1 {
		t.Fatal("owner or watermark changed across reconnect", e)
	}
	other, _, e := bindTrafficProducer(901, strings.Repeat("c", 32))
	if e != nil || other != owner {
		t.Fatal("same Master did not retain database identity", e)
	}
}

func TestResetTokenAllowsNewEmptyInstallAndPreservesExistingJournal(t *testing.T) {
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

	// Resetting token authorizes one-shot replacement while retaining the existing stream if same host reconnects.
	svc := &deviceGroupService{}
	if _, err := svc.ResetToken(context.Background(), nil, 900); err != nil {
		t.Fatal(err)
	}
	sameOwner, sameThrough, e := bindTrafficProducer(900, testTrafficStream)
	if e != nil || sameOwner != owner || sameThrough != 1 {
		t.Fatalf("same journal after ResetToken lost through: owner=%q through=%d err=%v", sameOwner, sameThrough, e)
	}
	// Once bound, unauthorized replacement is still rejected.
	if _, _, e := bindTrafficProducer(900, strings.Repeat("b", 32)); e == nil {
		t.Fatal("unauthorized replacement succeeded after stream bound")
	}

	// Resetting token again allows a wiped/reinstalled host with a fresh empty stream to bind.
	if _, err := svc.ResetToken(context.Background(), nil, 900); err != nil {
		t.Fatal(err)
	}
	newStream := strings.Repeat("d", 32)
	nextOwner, nextThrough, e := bindTrafficProducer(900, newStream)
	if e != nil || nextOwner != owner || nextThrough != 0 {
		t.Fatalf("authorized replacement failed: owner=%q through=%d err=%v", nextOwner, nextThrough, e)
	}
	// Consumed after rebind: a second un-authorized empty node must still be rejected.
	if _, _, e := bindTrafficProducer(900, strings.Repeat("e", 32)); e == nil {
		t.Fatal("second unauthorized replacement succeeded after rebind consumed")
	}
}
