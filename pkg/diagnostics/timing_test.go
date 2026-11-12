package diagnostics

import (
	"encoding/json"
	"math"
	"testing"
)

func TestRF08StageTimingTracksInFlightAndDisabled(t *testing.T) {
	old := Enabled.Swap(true)
	defer Enabled.Store(old)
	var stage Timing
	s := stage.Begin()
	if stage.Stats().Active != 1 || stage.Stats().Count != 0 {
		t.Fatal("active work counted complete")
	}
	s.End()
	v := stage.Stats()
	if v.Active != 0 || v.Count != 1 || v.TotalNS == 0 || v.MaxNS != v.LastNS {
		t.Fatal(v)
	}
	Enabled.Store(false)
	stage.Begin().End()
	if stage.Stats() != v {
		t.Fatal("disabled stage mutated")
	}
}
func TestRF08SnapshotByteBoundPreservesTotalsAndSignalsTruncation(t *testing.T) {
	old := Enabled.Swap(true)
	defer Enabled.Store(old)
	s := NewSnapshot("boot")
	s.Collection = &CollectionStats{}
	s.RulesTotal = 256
	s.PoolsTotal = 128
	for i := 0; i < 256; i++ {
		s.Rules = append(s.Rules, RuleStats{RuleID: uint(i + 1), UDP: &UDPStats{ReceivedPackets: math.MaxUint64, ReceivedBytes: math.MaxUint64}})
	}
	for i := 0; i < 128; i++ {
		p := PoolStats{ID: uint64(i + 1), Protocol: "quic"}
		for j := 0; j < 64; j++ {
			p.Slots = append(p.Slots, SlotStats{Slot: j, State: "connected", Dials: math.MaxUint64, DialErrors: math.MaxUint64, Opens: math.MaxUint64, OpenErrors: math.MaxUint64, Timeouts: math.MaxUint64, ReadBytes: math.MaxUint64, WriteBytes: math.MaxUint64})
		}
		s.Pools = append(s.Pools, p)
	}
	BoundSnapshot(s)
	b, e := json.Marshal(s)
	if e != nil || len(b) > MaxSnapshotBytes || s.RulesTotal != 256 || s.PoolsTotal != 128 || (!s.Collection.RulesTruncated && !s.Collection.PoolsTruncated) {
		t.Fatal("bounded snapshot discarded semantics", len(b), e)
	}
}
