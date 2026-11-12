package agent

import (
	"net"
	"hyperrelay/pkg/protocol"
	"testing"
	"time"
)

func TestHP01CounterRemainsBoundUntilActualCloseAndLateIOComplete(t *testing.T) {
	pm := NewPortManager()
	r := newRunningRule(protocol.RuleItem{ID: 771})
	r.traffic = pm.trafficDelta.Bind(r.item.ID)
	entered, allow := make(chan struct{}), make(chan struct{})
	r.outboundClose = func() error { close(entered); <-allow; r.traffic.Add(19); return nil }
	go r.close()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Close did not enter")
	}
	if len(pm.CollectTrafficReports()) != 0 || pm.trafficDelta.Len() != 1 {
		t.Fatal("close-in-progress counter retired")
	}
	select {
	case <-r.closed:
		t.Fatal("slow close reported done early")
	default:
	}
	close(allow)
	select {
	case <-r.closed:
	case <-time.After(time.Second):
		t.Fatal("Close did not finish")
	}
	result := pm.CollectTrafficReports()
	if len(result) != 1 || result[0].RuleID != 771 || result[0].Bytes != 19 || pm.trafficDelta.Len() != 0 {
		t.Fatal("late successful I/O lost or old index retained", result)
	}
}

func TestHP01FailedStartReleasesUnpublishedProducer(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	pm := NewPortManager()
	defer pm.CloseAll()
	_, err = pm.buildStagedRule(protocol.RuleItem{ID: 772, ListenPort: listener.Addr().(*net.TCPAddr).Port, Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 1}, nil)
	if err == nil {
		t.Fatal("occupied port unexpectedly admitted")
	}
	if len(pm.CollectTrafficReports()) != 0 || pm.trafficDelta.Len() != 0 {
		t.Fatal("failed runtime leaked producer identity")
	}
}
