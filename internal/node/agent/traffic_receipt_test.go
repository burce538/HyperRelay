package agent

import (
	"hyperrelay/pkg/protocol"
	"testing"
	"time"
)

func TestRF07PendingReceiptStallStopsNewWorkAndRecovers(t *testing.T) {
	j, e := openTrafficJournal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer j.close()
	if e = j.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: 123}}); e != nil {
		t.Fatal(e)
	}
	j.mu.Lock()
	j.pendingSince = time.Now().Add(-91 * time.Second)
	j.refreshStorage(j.journalBytes, nil)
	j.mu.Unlock()
	if j.allowNewTraffic() || j.storageStats().Reason != "pending_ack_stalled" {
		t.Fatal("stalled durable reception not protected")
	}
	p := j.pending()
	if e = j.acknowledge(protocol.TrafficAckPayload{Stream: p.Stream, Sequence: p.Sequence, Receipt: "unknown"}); e == nil || j.pending() == nil {
		t.Fatal("unknown receipt cleared batch")
	}
	if e = j.acknowledge(protocol.TrafficAckPayload{Stream: p.Stream, Sequence: p.Sequence, Receipt: "received"}); e != nil || !j.allowNewTraffic() {
		t.Fatal("durable received receipt did not recover", e)
	}
}
