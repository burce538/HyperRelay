package agent

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
)

func TestRF07StorageThresholdsAndNonblockingStaleAdmission(t *testing.T) {
	j, err := openTrafficJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer j.close()
	space := trafficSpace{available: 512 << 20, inodes: 1024, hasInodes: true}
	j.spaceProbe = func(string) (trafficSpace, error) { return space, nil }
	check := func(allowed bool) {
		t.Helper()
		if err := j.checkpoint(nil); err != nil {
			t.Fatal(err)
		}
		if j.allowNewTraffic() != allowed {
			t.Fatal("incorrect storage admission", j.storageStats())
		}
	}
	check(true)
	space.available = trafficStorageFloor - 1
	check(false)
	space.available = trafficStorageResume - 1
	check(false)
	space.available = trafficStorageResume
	check(true)
	space.inodes = 127
	check(false)
	space.inodes = 255
	check(false)
	space.inodes = 256
	check(true)
	space.readOnly = true
	check(false)
	space.readOnly = false
	check(true)
	j.spaceProbe = func(string) (trafficSpace, error) { return trafficSpace{}, errors.New("controlled probe failure") }
	check(false)
	j.spaceProbe = func(string) (trafficSpace, error) { return space, nil }
	check(true)
	j.mu.Lock()
	old := *j.health.Load()
	old.checkedAt = time.Now().Add(-11 * time.Second)
	j.health.Store(&old)
	// Acquiring journal.mu in business admission would deadlock this check.
	if j.allowNewTraffic() || j.storageStats().Reason != "storage_health_stale" {
		t.Fatal("stale sample admitted new work")
	}
	j.mu.Unlock()
}

func TestRF07UncertainCommitRetryDoesNotDoubleCollect(t *testing.T) {
	a := NewAgent(NodeConfig{StateDir: t.TempDir()})
	defer a.Stop()
	j := a.traffic
	j.syncDirectory = func(string) error { return errors.New("controlled directory sync failure") }
	a.portMgr.addTraffic(1, 123)
	a.checkpointTraffic()
	first := j.pending()
	if first == nil || first.Stats[0].Bytes != 123 || j.allowNewTraffic() || !j.storageStats().DurabilityUncertain {
		t.Fatal("uncertain commit lost bytes or admitted new work")
	}
	if len(a.portMgr.CollectTrafficReports()) != 0 {
		t.Fatal("visible commit delta was restored and would be billed twice")
	}
	j.syncDirectory = nil
	a.checkpointTraffic()
	if !j.allowNewTraffic() || j.storageStats().DurabilityUncertain || !reflect.DeepEqual(first, j.pending()) {
		t.Fatal("empty checkpoint failed to repair durability with same batch")
	}
	// ACK visibility uncertainty must also be retried instead of staying in a
	// permanently healthy-looking in-memory/no-write shortcut.
	j.syncDirectory = func(string) error { return errors.New("controlled ACK sync failure") }
	if err := j.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: first.Sequence}); err == nil || j.allowNewTraffic() {
		t.Fatal("uncertain ACK not reported")
	}
	j.syncDirectory = nil
	if err := j.checkpoint(nil); err != nil || !j.allowNewTraffic() {
		t.Fatal("ACK durability retry failed", err)
	}
	if j.pending() != nil {
		t.Fatal("already durably acknowledged batch revived")
	}
}

func TestRF07ReadBoundsAndPendingValidationPreserveOriginalFile(t *testing.T) {
	for _, kind := range []string{"oversize", "duplicate", "total_overflow", "backlog_count"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "traffic.json")
			state := trafficJournalState{Stream: "0123456789abcdef0123456789abcdef", Sequence: 1, Backlog: map[uint]uint64{}, Pending: &protocol.RuleReportPayload{Stream: "0123456789abcdef0123456789abcdef", Sequence: 1, Stats: []protocol.TrafficStatItem{{RuleID: 1, Bytes: 1}}}}
			switch kind {
			case "duplicate":
				state.Pending.Stats = append(state.Pending.Stats, state.Pending.Stats[0])
			case "total_overflow":
				state.Pending.Stats = []protocol.TrafficStatItem{{RuleID: 1, Bytes: math.MaxInt64}, {RuleID: 2, Bytes: 1}}
			case "backlog_count":
				for i := uint(1); i <= trafficBacklogLimit+1; i++ {
					state.Backlog[i] = 1
				}
			}
			data, _ := json.Marshal(state)
			if kind == "oversize" {
				data = make([]byte, trafficJournalLimit+1)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if j, err := openTrafficJournal(dir); err == nil {
				j.close()
				t.Fatal("invalid journal accepted")
			}
			after, _ := os.ReadFile(path)
			if !reflect.DeepEqual(data, after) {
				t.Fatal("invalid journal replaced during open")
			}
		})
	}
}

func TestRF07BatchTotalSplitsWithoutChangingPendingIdentity(t *testing.T) {
	j, err := openTrafficJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer j.close()
	if err := j.checkpoint([]protocol.TrafficStatItem{{RuleID: 1, Bytes: math.MaxInt64}, {RuleID: 2, Bytes: 1}}); err != nil {
		t.Fatal(err)
	}
	first := j.pending()
	if len(first.Stats) != 1 || first.Stats[0].Bytes != math.MaxInt64 || j.state.Backlog[2] != 1 {
		t.Fatal("batch total overflowed Master bound")
	}
	if err := j.checkpoint(nil); err != nil || !reflect.DeepEqual(first, j.pending()) {
		t.Fatal("retry mutated pending identity")
	}
	if err := j.acknowledge(protocol.TrafficAckPayload{Stream: first.Stream, Sequence: first.Sequence}); err != nil {
		t.Fatal(err)
	}
	if err := j.checkpoint(nil); err != nil {
		t.Fatal(err)
	}
	second := j.pending()
	if second.Sequence != first.Sequence+1 || len(second.Stats) != 1 || second.Stats[0].RuleID != 2 || second.Stats[0].Bytes != 1 {
		t.Fatal("remaining total lost")
	}
}

func TestRF07StorageGuardGatesNewTCPAndUDPSessionsOnly(t *testing.T) {
	tcp, udp := policyListenerPair(t, "127.0.0.1", "4")
	defer tcp.Close()
	defer udp.Close()
	go func() {
		for {
			c, e := tcp.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	go func() {
		var b [128]byte
		for {
			n, addr, e := udp.ReadFromUDP(b[:])
			if e != nil {
				return
			}
			_, _ = udp.WriteToUDP(b[:n], addr)
		}
	}()
	a := NewAgent(NodeConfig{StateDir: t.TempDir()})
	a.portMgr.directDial = (&net.Dialer{}).DialContext
	defer a.Stop()
	j := a.traffic
	available := uint64(512 << 20)
	j.spaceProbe = func(string) (trafficSpace, error) { return trafficSpace{available: available}, nil }
	port := policyFreePort(t)
	item := protocol.RuleItem{ID: 1, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: tcp.Addr().(*net.TCPAddr).Port, Protocol: "all"}
	if results := a.portMgr.SyncRules([]protocol.RuleItem{item}); len(results) != 1 || results[0].State != "running" {
		t.Fatal(results)
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	client, err := net.Dial("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	round := func(c net.Conn) bool {
		c.SetDeadline(time.Now().Add(time.Second))
		if _, e := c.Write([]byte("ok")); e != nil {
			return false
		}
		var b [2]byte
		_, e := io.ReadFull(c, b[:])
		return e == nil && string(b[:]) == "ok"
	}
	if !round(client) {
		t.Fatal("baseline TCP failed")
	}
	available = trafficStorageFloor - 1
	if err := j.checkpoint(nil); err != nil {
		t.Fatal(err)
	}
	if !round(client) {
		t.Fatal("storage protection terminated existing TCP")
	}
	denied, err := net.Dial("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	if round(denied) {
		t.Fatal("new TCP bypassed storage guard")
	}
	denied.Close()
	packet, err := net.Dial("udp4", address)
	if err != nil {
		t.Fatal(err)
	}
	if round(packet) {
		t.Fatal("new UDP source bypassed storage guard")
	}
	packet.Close()
	available = trafficStorageResume
	if err := j.checkpoint(nil); err != nil {
		t.Fatal(err)
	}
	resumed, err := net.Dial("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	if !round(resumed) {
		t.Fatal("new TCP did not recover")
	}
	resumed.Close()
	packet, err = net.Dial("udp4", address)
	if err != nil {
		t.Fatal(err)
	}
	if !round(packet) {
		t.Fatal("new UDP did not recover")
	}
	packet.Close()
}
