package forwarder

import (
	"context"
	"net"
	"testing"
	"time"

	"hyperrelay/pkg/pool"
)

func udpEchoTarget(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		b := make([]byte, 65535)
		for {
			n, a, err := conn.ReadFromUDP(b)
			if err != nil {
				return
			}
			conn.WriteToUDP(b[:n], a)
		}
	}()
	return conn
}
func udpPolicyClient(t *testing.T, f *UDPForwarder, source string) *net.UDPConn {
	t.Helper()
	client, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.ParseIP(source)}, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: f.listener.LocalAddr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}
func udpMustBeDenied(t *testing.T, client *net.UDPConn) {
	t.Helper()
	client.SetDeadline(time.Now().Add(100 * time.Millisecond))
	client.Write([]byte("denied"))
	var b [32]byte
	if _, err := client.Read(b[:]); err == nil {
		t.Fatal("traffic exceeded admission policy")
	}
}

func TestUDPAdmissionAndIPLeaseAreReleasedOnExpiry(t *testing.T) {
	target := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
	f.SetRulePolicy(NewRulePolicy(2, 1, 0, nil), NewLoadBalancer("round", []string{target.LocalAddr().String()}))
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	first := udpPolicyClient(t, f, "127.0.0.1")
	second := udpPolicyClient(t, f, "127.0.0.1")
	third := udpPolicyClient(t, f, "127.0.0.1")
	otherIP := udpPolicyClient(t, f, "127.0.0.2")
	udpRoundTrip(t, first)
	udpRoundTrip(t, second)
	udpMustBeDenied(t, third)
	udpMustBeDenied(t, otherIP)
	if f.Stats().PolicyDrops < 2 || f.policy.ActiveConnections() != 2 {
		t.Fatal("UDP policy did not account active sessions")
	}
	f.expireSessions(time.Now().Add(2*time.Minute), time.Minute)
	// Expiry stops sessions; admission remains owned until their sender/reader
	// work actually exits. Do not treat the index removal as a resource join.
	deadline := time.Now().Add(time.Second)
	for f.policy.ActiveConnections() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("expired UDP work retained admission")
		}
		time.Sleep(time.Millisecond)
	}
	udpRoundTrip(t, otherIP)
	if f.policy.ActiveConnections() != 1 {
		t.Fatal("expired UDP leases were not released")
	}
	f.Close()
	if f.policy.ActiveConnections() != 0 {
		t.Fatal("UDP close leaked admission leases")
	}
}

func TestUDPQueueAndByteBudgetRemainBoundedWhileDialHangs(t *testing.T) {
	for _, queueLimited := range []bool{false, true} {
		f, _ := NewUDPForwarderWithDialer(1, 0, "blocked:1", func(ctx context.Context, _, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() })
		f.bufferBudget = pool.NewByteBudget(2 * pool.BufferSize)
		if queueLimited {
			f.queueDepth = 1
			f.bufferBudget = pool.NewByteBudget(8 * pool.BufferSize)
		}
		if err := f.Start(nil); err != nil {
			t.Fatal(err)
		}
		client := udpPolicyClient(t, f, "127.0.0.1")
		for i := 0; i < 100; i++ {
			client.Write(make([]byte, 1400))
		}
		deadline := time.Now().Add(time.Second)
		for {
			stats := f.Stats()
			if stats.ResourceDrops+stats.QueueDrops > 0 {
				break
			}
			if time.Now().After(deadline) {
				f.Close()
				t.Fatal("overload did not reach a budget")
			}
			time.Sleep(time.Millisecond)
		}
		stats := f.Stats()
		if stats.PeakBufferBytes > f.bufferBudget.Limit() || stats.Sessions != 1 || stats.Pending != 1 {
			t.Fatalf("unbounded pending source: %+v", stats)
		}
		if queueLimited && stats.QueueDrops == 0 {
			t.Fatal("full queue did not report drop")
		}
		f.Close()
		if f.Stats().QueuedBufferBytes != 0 || f.policy.ActiveConnections() != 0 {
			t.Fatal("closing pending source leaked owned buffers/leases")
		}
	}
}

func TestUDPExplicitIOFailureMovesFailoverSession(t *testing.T) {
	dead, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	deadAddr := dead.LocalAddr().String()
	dead.Close()
	healthy := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, deadAddr)
	f.SetRulePolicy(NewRulePolicy(0, 0, 0, nil), NewLoadBalancer("failover", []string{deadAddr, healthy.LocalAddr().String()}))
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	client := udpPolicyClient(t, f, "127.0.0.1")
	udpMustBeDenied(t, client) // UDP dial success alone is not backend health.
	deadline := time.Now().Add(time.Second)
	for f.Stats().ReadErrors == 0 {
		if time.Now().After(deadline) {
			t.Fatal("ICMP failure did not retire target")
		}
		time.Sleep(time.Millisecond)
	}
	udpRoundTrip(t, client)
}

func TestUDPIPHashDoesNotIncludeSourcePort(t *testing.T) {
	lb := NewLoadBalancer("ip_hash", []string{"127.0.0.1:10001", "127.0.0.1:10002", "127.0.0.1:10003"})
	_, expected := lb.SelectTarget(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 1})
	for port := 2; port < 100; port++ {
		_, got := lb.SelectTarget(&net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: port})
		if got != expected {
			t.Fatal("UDP IP hash changed with source port")
		}
	}
}

func TestSharedUserBandwidthIsNotMultipliedByRuleCount(t *testing.T) {
	parent := NewRulePolicy(0, 0, 12500, nil)
	first, second := NewRulePolicy(0, 0, 0, parent), NewRulePolicy(0, 0, 0, parent)
	if err := first.WaitN(context.Background(), parent.bandwidth.BurstBytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := second.WaitN(ctx, 1250); err == nil {
		t.Fatal("second rule received a separate user bandwidth burst")
	}
	independent := NewRulePolicy(0, 0, 0, NewRulePolicy(0, 0, 12500, nil))
	if err := independent.WaitN(ctx, 1250); err != nil {
		t.Fatal("one user's exhausted bucket affected another user")
	}
}

func TestUDPRoundRobinSelectsOncePerSource(t *testing.T) {
	var targets []string
	for _, name := range []string{"A", "B"} {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		targets = append(targets, conn.LocalAddr().String())
		go func(prefix string) {
			var b [64]byte
			for {
				n, addr, err := conn.ReadFromUDP(b[:])
				if err != nil {
					return
				}
				conn.WriteToUDP(append([]byte(prefix), b[:n]...), addr)
			}
		}(name)
	}
	f, _ := NewUDPForwarder(1, 0, targets[0])
	f.SetRulePolicy(NewRulePolicy(0, 0, 0, nil), NewLoadBalancer("round", targets))
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i, name := range []string{"A", "B"} {
		client := udpPolicyClient(t, f, "127.0.0.1")
		for packet := 0; packet < 3; packet++ {
			client.SetDeadline(time.Now().Add(time.Second))
			client.Write([]byte("ping"))
			var b [64]byte
			n, err := client.Read(b[:])
			if err != nil || string(b[:n]) != name+"ping" {
				t.Fatalf("source %d changed target within session: %q %v", i, b[:n], err)
			}
		}
	}
}

func TestUDPResourceSessionCapAndRetiredRateWait(t *testing.T) {
	target := udpEchoTarget(t)
	f, _ := NewUDPForwarder(1, 0, target.LocalAddr().String())
	f.maxSessions = 1
	if err := f.Start(nil); err != nil {
		t.Fatal(err)
	}
	first, second := udpPolicyClient(t, f, "127.0.0.1"), udpPolicyClient(t, f, "127.0.0.1")
	udpRoundTrip(t, first)
	udpMustBeDenied(t, second)
	if f.Stats().ResourceDrops == 0 || f.Stats().Sessions != 1 {
		t.Fatal("UDP hard session budget exceeded")
	}
	f.Close()
	limited, _ := NewUDPForwarder(2, 0, target.LocalAddr().String())
	policy := NewRulePolicy(0, 0, 1000, nil) // 100ms token wait fits the packet's 5s budget.
	policy.WaitN(context.Background(), policy.bandwidth.BurstBytes())
	limited.SetRulePolicy(policy, NewLoadBalancer("round", []string{target.LocalAddr().String()}))
	if err := limited.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer limited.Close()
	client := udpPolicyClient(t, limited, "127.0.0.1")
	client.Write(make([]byte, 100))
	deadline := time.Now().Add(time.Second)
	for limited.Stats().QueuedBufferBytes == 0 || limited.Stats().Pending != 0 {
		if time.Now().After(deadline) {
			t.Fatal("rate wait not established")
		}
		time.Sleep(time.Millisecond)
	}
	limited.expireSessions(time.Now().Add(2*time.Minute), time.Minute)
	for limited.Stats().QueuedBufferBytes != 0 {
		if time.Now().After(deadline) {
			t.Fatal("retired session retained a token waiter/buffer")
		}
		time.Sleep(time.Millisecond)
	}
}
