package nativebudget

import "testing"

func TestHP04DisabledDetailKeepsHardAdmission(t *testing.T) {
	before := classTracking
	ConfigureClassTracking(false)
	defer ConfigureClassTracking(before)
	b := New(nil, 64)
	var c, denied Claim
	defer c.Release()
	if !c.AcquireKind(b, 64, StreamFrame) || denied.AcquireKind(b, 1, Packet) || b.Stats().Used != 64 {
		t.Fatal("detail switch affected hard limit")
	}
	if ClassTrackingEnabled() || ClassBreakdown() != nil {
		t.Fatal("disabled detail was reported as available zero")
	}
	c.Release()
	if b.Stats().Used != 0 {
		t.Fatal("disabled detail affected refund")
	}
}

func TestHP04KindAtAcquireAndRepeatedKindKeepExactTotals(t *testing.T) {
	b := New(nil, 64)
	var c Claim
	if !c.AcquireKind(b, 32, StreamFrame) {
		t.Fatal("admission")
	}
	initial := ClassUsage()
	if initial[StreamFrame] != 32 || initial[General] != 0 {
		t.Fatal("wrong initial category", initial)
	}
	c.SetKind(StreamFrame)
	if ClassUsage() != initial {
		t.Fatal("idempotent category changed totals")
	}
	c.SetKind(Packet)
	if got := ClassUsage(); got[Packet] != 32 || got[StreamFrame] != 0 {
		t.Fatal("real category migration lost")
	}
	c.Release()
	if got := ClassUsage(); got[Packet] != 0 || got[StreamFrame] != 0 {
		t.Fatal("release did not undo category")
	}
}
