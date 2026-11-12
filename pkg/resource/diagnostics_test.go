package resource

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRF08BudgetObservationDoesNotFreezeConfigAndKeepsDenials(t *testing.T) {
	s := tcpBudgetSource{budget: NewTCPWorkBudget(1)}
	v := readWork(&s.mu, &s.budget)
	if !v.Available || v.Limit != 1 || s.started {
		t.Fatal(v)
	}
	if e := s.configure(2); e != nil {
		t.Fatal("observation froze startup", e)
	}
	b := s.budget
	if !b.TryAcquire() || !b.TryAcquire() || b.TryAcquire() {
		t.Fatal("fixture admission")
	}
	v = readWork(&s.mu, &s.budget)
	if v.Used != 2 || v.Peak != 2 || v.Denied != 1 {
		t.Fatal(v)
	}
	b.Release()
	b.Release()
	if v.Used != 2 {
		t.Fatal("snapshot changed after release")
	}
}
func TestRF08BudgetObservationBusyAndNoEndpointLabels(t *testing.T) {
	b := NewPendingBudget(4, 2, 1)
	p, e := b.Begin(3)
	if e != nil {
		t.Fatal(e)
	}
	defer p.End()
	if _, e = b.Begin(3); e == nil {
		t.Fatal("fixture quota not reached")
	}
	b.mu.Lock()
	if b.observation().Available {
		b.mu.Unlock()
		t.Fatal("busy budget read")
	}
	b.peers["private-user:password@192.0.2.7"] = 1
	b.mu.Unlock()
	s := b.observation()
	if !s.Available || s.RuleDenied != 1 || s.RuleEntries != 1 || s.PeerEntries != 1 || s.RuleLimit != 1 {
		t.Fatal(s)
	}
	encoded, _ := json.Marshal(s)
	if strings.Contains(string(encoded), "password") || strings.Contains(string(encoded), "192.0.2.7") {
		t.Fatal("identity label leaked")
	}
	b.mu.Lock()
	delete(b.peers, "private-user:password@192.0.2.7")
	b.mu.Unlock()
}
