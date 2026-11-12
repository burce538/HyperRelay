package agent

import (
	"strconv"
	"sync"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
)

func TestRF02OutboundCleanupDoesNotBlockControlAndBoundsReplacement(t *testing.T) {
	pm := NewPortManager()
	a, conn, acks := rf02ControlFixture(t, pm, func() {})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	a.applyOutboundPolicy(protocol.OutboundPolicy{})
	for i := 0; i < 17; i++ {
		a.outboundMu.Lock()
		r := a.outbound
		if r.dialer != nil {
			closeProvider := r.dialer.Close
			r.closeHook = func() error { <-release; return closeProvider() }
		}
		a.outboundMu.Unlock()
		done := make(chan struct{})
		go func(i int) {
			a.applyOutboundPolicy(protocol.OutboundPolicy{Type: "http", Link: "http://127.0.0.1:" + strconv.Itoa(9000+i)})
			close(done)
		}(i)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("provider cleanup blocked policy reception")
		}
	}
	a.outboundMu.RLock()
	n := len(a.outboundRetiring)
	status := a.outbound.status
	a.outboundMu.RUnlock()
	if n > 17 || n < 16 || status.Error != outboundCleanupFull {
		t.Fatal("cleanup admission watermark not enforced", n, status.Error)
	}
	if c, e := a.dialOutbound("tcp", "127.0.0.1:9"); c != nil || e == nil {
		t.Fatal("budget refusal fell back to direct")
	}
	item := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 9}
	rf02ControlSend(t, conn, 1, item)
	rf02ControlReceipt(t, a, conn)
	rf02WaitListener(t, item.ListenPort)
	select {
	case <-acks:
		t.Fatal("unreclaimed outbound providers acknowledged complete")
	default:
	}
	unblock()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		a.outboundMu.RLock()
		n = len(a.outboundRetiring)
		a.outboundMu.RUnlock()
		if n == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if n != 0 {
		t.Fatal("provider finalizers did not drain", n)
	}
	rf02ControlWaitACK(t, acks, 1)
	// A retry of the same desired fingerprint may now construct the provider.
	a.applyOutboundPolicy(protocol.OutboundPolicy{Type: "http", Link: "http://127.0.0.1:9016"})
	if a.outboundSnapshot().Error != "" {
		t.Fatal("same policy could not recover after cleanup")
	}
}
