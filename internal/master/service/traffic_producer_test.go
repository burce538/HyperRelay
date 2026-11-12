package service

import (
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
