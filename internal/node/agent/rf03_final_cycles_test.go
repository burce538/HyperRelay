package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/tunnel"
)

func rf03LiveBudgets() map[string]int64 {
	bytes, _, sessions := forwarder.UDPGlobalResources()
	in := resource.ProcessInbound().Stats()
	out := resource.ProcessOutbound().Stats()
	pending := resource.ProcessPending().Stats()
	_, pools := tunnel.GlobalSharedManager.Diagnostics()
	return map[string]int64{"native_bytes": tunnel.NativeMemoryDiagnostics().Used, "native_reserved": tunnel.NativeMemoryDiagnostics().Reserved, "tcp": resource.ProcessTCP().Used(), "authorized_udp": resource.ProcessAuthorizedUDP().Used(), "listeners": resource.ProcessListeners().Used(), "inbound_owners": in.Transports, "authorizing": in.Authorizing, "outbound_reserved": out.Reserved, "outbound_endpoints": out.PeerEntries, "pending": pending.Used, "pending_rules": pending.RuleEntries, "pending_peers": pending.PeerEntries, "udp_bytes": bytes, "udp_ingress_sessions": sessions, "quic_application_bytes": tunnel.QUICDiagnostics().ReceiveBufferBytes, "shared_pools": int64(pools)}
}
func rf03BudgetsEqual(a, b map[string]int64) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

type rf03MemorySample struct {
	HeapAlloc, HeapObjects uint64
	Goroutines, FDs        int
	RSS                    int64
}

func rf03Sample() rf03MemorySample {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s := rf03MemorySample{HeapAlloc: m.HeapAlloc, HeapObjects: m.HeapObjects, Goroutines: runtime.NumGoroutine(), FDs: -1, RSS: -1}
	if entries, e := os.ReadDir("/proc/self/fd"); e == nil {
		s.FDs = len(entries)
	}
	if raw, e := os.ReadFile("/proc/self/statm"); e == nil {
		f := strings.Fields(string(raw))
		if len(f) > 1 {
			pages, _ := strconv.ParseInt(f[1], 10, 64)
			s.RSS = pages * int64(os.Getpagesize())
		}
	}
	return s
}
func TestRF03FinalNativeAndBudgetCycles(t *testing.T) {
	// Bounded correctness/reclamation work, not a peak or long-soak claim.
	const rounds = 20
	target, udp := policyListenerPair(t, "127.0.0.1", "4")
	defer target.Close()
	defer udp.Close()
	go func() {
		for {
			c, e := target.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, a, e := udp.ReadFromUDP(buf)
			if e != nil {
				return
			}
			udp.WriteToUDP(buf[:n], a)
		}
	}()
	identity := tunnel.NewIdentity()
	security := tunnel.NewServerSecurity(tunnel.NewIdentity())
	security.AllowPlaintext = true
	defer security.Close()
	port := udp.LocalAddr().(*net.UDPAddr).Port
	policy := protocol.TunnelPolicy{LeaseUntil: time.Now().Add(2 * time.Minute).Unix()}
	for i := 0; i < 4; i++ {
		policy.Grants = append(policy.Grants, protocol.TunnelGrant{Peer: identity.PublicKey(), Scope: uint(i + 21), Protocol: "all", Targets: []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}})
	}
	security.Apply(policy)
	tcpPort, quicPort := policyFreePort(t), policyFreePort(t)
	ts := tunnel.NewTLSTunnelServer(tcpPort)
	ts.SetSecurity(security)
	if e := ts.Start(); e != nil {
		t.Fatal(e)
	}
	defer ts.Close()
	qs := tunnel.NewQUICTunnelServer(quicPort, nil)
	qs.SetSecurity(security)
	if e := qs.Start(); e != nil {
		t.Fatal(e)
	}
	defer qs.Close()
	// The persistent QUIC listener owns its idle receive batch. Start() returns
	// before that goroutine allocates the batch; capture a settled live baseline.
	baselineBudgets := rf03LiveBudgets()
	settle := time.Now().Add(time.Second)
	stable := 0
	for stable < 3 {
		time.Sleep(10 * time.Millisecond)
		next := rf03LiveBudgets()
		if next["native_bytes"] > 0 && next["native_reserved"] == 0 && next["outbound_reserved"] == 0 && next["inbound_owners"] == 0 && rf03BudgetsEqual(baselineBudgets, next) {
			stable++
		} else {
			stable = 0
		}
		baselineBudgets = next
		if time.Now().After(settle) {
			t.Fatal("persistent listener did not reach idle baseline", baselineBudgets)
		}
	}
	currentRound := -1
	waitBudgets := func() {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for !rf03BudgetsEqual(baselineBudgets, rf03LiveBudgets()) {
			if time.Now().After(end) {
				stack := make([]byte, 1<<20)
				n := runtime.Stack(stack, true)
				t.Logf("RF03_RECLAMATION_STACK round=%d\n%s", currentRound, stack[:n])
				t.Fatalf("live budgets did not return: round=%d before=%v after=%v", currentRound, baselineBudgets, rf03LiveBudgets())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	run := func(round int) uint64 {
		currentRound = round
		pm := NewPortManager()
		defer pm.CloseAll()
		pm.poolSize = 1
		pm.identity = identity
		pm.trustPrivateNetwork = true
		pm.clientOptions = tunnel.ClientOptions{ForceUDPStream: round%2 == 1}
		kinds := []string{"tls_simple", "http", "ws", "quic"}
		items := make([]protocol.RuleItem, 4)
		expected := make(map[uint]uint64)
		for i, kind := range kinds {
			remotePort := tcpPort
			if kind == "quic" {
				remotePort = quicPort
			}
			items[i] = protocol.RuleItem{ID: uint(i + 21), UserID: int64(7 + i%2), ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: port, Protocol: "all", TunnelType: kind, TunnelAddr: net.JoinHostPort("127.0.0.1", strconv.Itoa(remotePort)), TunnelPeerKey: security.Identity.PublicKey(), TunnelEpoch: fmt.Sprintf("rf03-final-%d", round)}
		}
		for _, r := range pm.SyncRules(items) {
			if r.State != "running" {
				t.Fatal(r)
			}
		}
		for i, item := range items {
			address := net.JoinHostPort("127.0.0.1", strconv.Itoa(item.ListenPort))
			payload := []byte(fmt.Sprintf("rf03-%d-%s-tcp", round, kinds[i]))
			c, e := net.DialTimeout("tcp4", address, time.Second)
			if e != nil {
				t.Fatal(e)
			}
			c.SetDeadline(time.Now().Add(2 * time.Second))
			if _, e = c.Write(payload); e != nil {
				c.Close()
				t.Fatal(e)
			}
			if e = c.(*net.TCPConn).CloseWrite(); e != nil {
				c.Close()
				t.Fatal(e)
			}
			out := make([]byte, len(payload))
			if _, e = io.ReadFull(c, out); e != nil || string(out) != string(payload) {
				c.Close()
				t.Fatal("TCP payload", e)
			}
			c.Close()
			expected[item.ID] += 2 * uint64(len(payload))
			packet := []byte(fmt.Sprintf("rf03-%d-%s-udp", round, kinds[i]))
			u, e := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: item.ListenPort})
			if e != nil {
				t.Fatal(e)
			}
			u.SetDeadline(time.Now().Add(2 * time.Second))
			u.Write(packet)
			buf := make([]byte, 2048)
			n, e := u.Read(buf)
			u.Close()
			if e != nil || string(buf[:n]) != string(packet) {
				t.Fatal("UDP payload", kinds[i], e)
			}
			expected[item.ID] += 2 * uint64(len(packet))
		}
		pm.mu.RLock()
		parents := make([]*forwarder.RulePolicy, 0, len(pm.userPolicies))
		for _, entry := range pm.userPolicies {
			parents = append(parents, entry.policy)
		}
		pm.mu.RUnlock()
		if round == -1 {
			// Exercise real grant revocation while UDP targets are live so the
			// existing lazy eight-worker cleanup pool belongs to the baseline.
			security.Apply(protocol.TunnelPolicy{LeaseUntil: time.Now().Add(2 * time.Minute).Unix()})
			security.Apply(policy)
		}
		if round%5 == 0 {
			for i := range items {
				items[i].UserLimits.ConnectionLimit = 128
			}
			for _, r := range pm.SyncRules(items) {
				if r.State != "running" {
					t.Fatal(r)
				}
			}
		}
		pm.SyncRules(nil)
		if len(pm.rules) != 0 || len(pm.userPolicies) != 0 || len(pm.retiring) != 0 || len(pm.preparing) != 0 {
			t.Fatal("rule/user lifecycle retained an index")
		}
		for _, p := range parents {
			if p.UDPBufferStats().Used != 0 {
				t.Fatal("retired user byte owner retained")
			}
		}
		reports := pm.CollectTrafficReports()
		if len(reports) != 4 {
			t.Fatal("accounting rule count", len(reports))
		}
		var bytes uint64
		for _, r := range reports {
			if r.Bytes != expected[r.RuleID] {
				t.Fatal("accounting mismatch", r.RuleID, r.Bytes, expected[r.RuleID])
			}
			bytes += r.Bytes
		}
		waitBudgets()
		return bytes
	}
	run(-1)
	waitBudgets()
	time.Sleep(50 * time.Millisecond)
	base := rf03Sample()
	samples := []rf03MemorySample{base}
	var total uint64
	for i := 0; i < rounds; i++ {
		total += run(i)
		if (i+1)%10 == 0 {
			samples = append(samples, rf03Sample())
		}
	}
	end := time.Now().Add(5 * time.Second)
	var final rf03MemorySample
	for {
		final = rf03Sample()
		if final.Goroutines <= base.Goroutines+4 && (base.FDs < 0 || final.FDs <= base.FDs) {
			break
		}
		if time.Now().After(end) {
			stack := make([]byte, 1<<20)
			n := runtime.Stack(stack, true)
			t.Logf("RF03_RUNTIME_STACK\n%s", stack[:n])
			t.Fatalf("runtime workers/FDs did not settle: before=%+v after=%+v", base, final)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if final.HeapAlloc > base.HeapAlloc+32<<20 || final.HeapObjects > base.HeapObjects+5000 {
		t.Fatalf("heap did not plateau: before=%+v after=%+v", base, final)
	}
	if base.RSS >= 0 && final.RSS > base.RSS+64<<20 {
		t.Fatalf("RSS growth exceeded declared short-cycle margin: before=%+v after=%+v", base, final)
	}
	raw, _ := json.Marshal(map[string]any{"rounds": rounds, "protocols": 4, "quic_modes": "alternating auto and stream", "billed_bytes": total, "budgets_before": baselineBudgets, "budgets_after": rf03LiveBudgets(), "samples": samples, "final": final, "heap_growth_margin_bytes": 32 << 20, "heap_object_margin": 5000, "goroutine_margin": 4, "fd_margin": 0, "rss_growth_margin_bytes": 64 << 20, "go": runtime.Version(), "scope": "short bounded cycle reclamation; no peak/capacity/long-soak claim"})
	t.Log("RF03_FINAL_CYCLES " + string(raw))
}
