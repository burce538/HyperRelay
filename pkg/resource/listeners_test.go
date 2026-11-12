package resource

import "testing"

func TestListenerBudgetStartupAndValues(t *testing.T) {
	s := listenerSource{budget: NewListenerBudget(1)}
	if s.configure(0) == nil {
		t.Fatal("invalid limit")
	}
	if e := s.configure(2); e != nil {
		t.Fatal(e)
	}
	old := s.get()
	if s.configure(3) == nil || s.get() != old {
		t.Fatal("live budget replaced")
	}
	for raw, valid := range map[string]bool{"1024": true, "1": true, "0": false, "-1": false, "": false, "bad": false, "9223372036854775808": false} {
		_, e := ParseListenerLimit(raw)
		if (e == nil) != valid {
			t.Fatal(raw, e)
		}
	}
}
