package resource

import "testing"

func TestAuthorizedUDPIndependentCounterAndStartup(t *testing.T) {
	b, tcp := NewAuthorizedUDPBudget(1), NewTCPWorkBudget(1)
	if !b.TryAcquire() || b.TryAcquire() || !tcp.TryAcquire() {
		t.Fatal("independent work bounds failed")
	}
	b.Release()
	tcp.Release()
	if b.Used() != 0 || b.Denied() != 1 || b.kind != "authorized_udp" || tcp.kind != "process_tcp" {
		t.Fatal("counter/report scope")
	}
	s := authorizedUDPSource{budget: NewAuthorizedUDPBudget(1)}
	if s.configure(0) == nil {
		t.Fatal("invalid config")
	}
	if e := s.configure(2); e != nil {
		t.Fatal(e)
	}
	old := s.get()
	if s.configure(3) == nil || s.get() != old {
		t.Fatal("live source replaced")
	}
	for raw, valid := range map[string]bool{"4096": true, "1": true, "0": false, "-1": false, "bad": false, "": false, "9223372036854775808": false} {
		_, e := ParseAuthorizedUDPLimit(raw)
		if (e == nil) != valid {
			t.Fatal(raw, e)
		}
	}
}
