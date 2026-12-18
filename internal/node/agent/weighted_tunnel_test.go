package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
)

type stubTransport struct {
	streamCalls atomic.Int64
	packetCalls atomic.Int64
	fail        atomic.Bool
}

func (s *stubTransport) OpenStreamContext(ctx context.Context, host string, port int) (net.Conn, error) {
	s.streamCalls.Add(1)
	if s.fail.Load() {
		return nil, errors.New("backend unreachable")
	}
	a, b := net.Pipe()
	_ = b.Close()
	return a, nil
}

func (s *stubTransport) OpenPacketChannelContext(ctx context.Context, host string, port int) (tunnel.PacketChannel, error) {
	s.packetCalls.Add(1)
	if s.fail.Load() {
		return nil, errors.New("udp backend unreachable")
	}
	return nil, nil
}

func (s *stubTransport) Close() error { return nil }

func TestWeightedTunnelTransport_SmoothRatioAndFailover(t *testing.T) {
	b1 := &stubTransport{}
	b2 := &stubTransport{}
	now := time.Now()
	wt := newWeightedTunnelTransport([]*weightedTunnelBackend{
		{addr: "10.0.0.1:28888", weight: 3, transport: b1},
		{addr: "10.0.0.2:28888", weight: 1, transport: b2},
	})
	wt.cooldown = 5 * time.Second
	wt.now = func() time.Time { return now }

	// 1. Verify exact 3:1 distribution across 40 TCP + 40 UDP dials
	for i := 0; i < 40; i++ {
		conn, err := wt.OpenStreamContext(context.Background(), "example.com", 443)
		if err != nil {
			t.Fatalf("stream %d failed: %v", i, err)
		}
		_ = conn.Close()
		if _, err := wt.OpenPacketChannelContext(context.Background(), "example.com", 53); err != nil {
			t.Fatalf("packet %d failed: %v", i, err)
		}
	}
	if b1.streamCalls.Load() != 30 || b2.streamCalls.Load() != 10 {
		t.Fatalf("expected 30:10 TCP stream ratio, got %d:%d", b1.streamCalls.Load(), b2.streamCalls.Load())
	}
	if b1.packetCalls.Load() != 30 || b2.packetCalls.Load() != 10 {
		t.Fatalf("expected 30:10 UDP packet ratio, got %d:%d", b1.packetCalls.Load(), b2.packetCalls.Load())
	}

	// 2. Fail backend 1 -> immediate failover to backend 2 + cooldown skips backend 1
	b1.streamCalls.Store(0)
	b2.streamCalls.Store(0)
	b1.fail.Store(true)
	for i := 0; i < 8; i++ {
		conn, err := wt.OpenStreamContext(context.Background(), "example.com", 443)
		if err != nil {
			t.Fatalf("failover call %d failed: %v", i, err)
		}
		_ = conn.Close()
	}
	if b2.streamCalls.Load() != 8 {
		t.Fatalf("expected all 8 failover calls handled by b2, got b1=%d b2=%d", b1.streamCalls.Load(), b2.streamCalls.Load())
	}
	if b1.streamCalls.Load() > 1 {
		t.Fatalf("expected b1 probed at most once before cooldown, got %d", b1.streamCalls.Load())
	}

	// 3. Recover backend 1 and advance past cooldown -> traffic resumes 3:1
	b1.fail.Store(false)
	now = now.Add(6 * time.Second)
	b1.streamCalls.Store(0)
	b2.streamCalls.Store(0)
	for i := 0; i < 8; i++ {
		conn, err := wt.OpenStreamContext(context.Background(), "example.com", 443)
		if err != nil {
			t.Fatalf("post-recovery call %d failed: %v", i, err)
		}
		_ = conn.Close()
	}
	if b1.streamCalls.Load() != 6 || b2.streamCalls.Load() != 2 {
		t.Fatalf("expected 6:2 ratio after recovery, got %d:%d", b1.streamCalls.Load(), b2.streamCalls.Load())
	}
}

func TestSameRuleOperationDetectsBackendWeightChanges(t *testing.T) {
	base := protocol.RuleItem{
		ID: 1, ListenPort: 10000, TargetHost: "1.1.1.1", TargetPort: 443, Protocol: "tcp",
		TunnelType: "tls_simple", TunnelAddr: "10.0.0.1:28888", TunnelPeerKey: "k1",
		TunnelBackends: []protocol.TunnelEndpoint{
			{Addr: "10.0.0.1:28888", PeerKey: "k1", Weight: 1},
			{Addr: "10.0.0.2:28888", PeerKey: "k2", Weight: 1},
		},
	}
	changed := base
	changed.TunnelBackends = []protocol.TunnelEndpoint{
		{Addr: "10.0.0.1:28888", PeerKey: "k1", Weight: 5},
		{Addr: "10.0.0.2:28888", PeerKey: "k2", Weight: 1},
	}
	if sameRuleOperation(base, changed) {
		t.Fatal("expected sameRuleOperation to detect backend weight change")
	}
}

func TestWeightedMultiOutbound_RealTLSForwardingAndFailover(t *testing.T) {
	// Start local TCP echo target
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	echoHost, echoPortStr, _ := net.SplitHostPort(echoLn.Addr().String())
	var echoPort int
	fmt.Sscanf(echoPortStr, "%d", &echoPort)

	inID := tunnel.NewIdentity()
	outID1 := tunnel.NewIdentity()
	outID2 := tunnel.NewIdentity()

	var hits1, hits2 atomic.Int64
	startOutbound := func(id *tunnel.Identity, counter *atomic.Int64) (*tunnel.TLSTunnelServer, string) {
		lnProbe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := lnProbe.Addr().(*net.TCPAddr).Port
		_ = lnProbe.Close()

		sec := tunnel.NewServerSecurity(id)
		st := sec.Apply(protocol.TunnelPolicy{
			LeaseUntil: time.Now().Add(90 * time.Second).Unix(),
			Grants: []protocol.TunnelGrant{{
				Scope:    77,
				Peer:     inID.PublicKey(),
				Protocol: "tcp",
				Targets:  []string{echoLn.Addr().String()},
			}},
		})
		if !st.Ready || st.Error != "" {
			t.Fatalf("unexpected tunnel security status: %+v", st)
		}
		srv := tunnel.NewTLSTunnelServer(port, func(network, address string) (net.Conn, error) {
			counter.Add(1)
			return net.DialTimeout(network, address, 3*time.Second)
		})
		if err := srv.SetSecurity(sec); err != nil {
			t.Fatal(err)
		}
		if err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.Close(); sec.Close() })
		return srv, fmt.Sprintf("127.0.0.1:%d", port)
	}

	srv1, addr1 := startOutbound(outID1, &hits1)
	_, addr2 := startOutbound(outID2, &hits2)

	// Pick free listen port for inbound rule
	inProbe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenPort := inProbe.Addr().(*net.TCPAddr).Port
	_ = inProbe.Close()

	pm := NewPortManager()
	pm.identity = inID
	pm.poolSize = 2
	pm.clientOptions = tunnel.ClientOptions{DisablePrewarm: true}
	pm.trafficAdmission = func() bool { return true }
	defer pm.CloseAll()

	item := protocol.RuleItem{
		ID:            77,
		Name:          "weighted-tls-test",
		ListenPort:    listenPort,
		TargetHost:    echoHost,
		TargetPort:    echoPort,
		Targets:       []string{echoLn.Addr().String()},
		Protocol:      "tcp",
		TunnelType:    "tls_simple",
		TunnelAddr:    addr1,
		TunnelPeerKey: outID1.PublicKey(),
		TunnelEpoch:   "e1",
		TunnelBackends: []protocol.TunnelEndpoint{
			{Addr: addr1, PeerKey: outID1.PublicKey(), Epoch: "e1", Weight: 3},
			{Addr: addr2, PeerKey: outID2.PublicKey(), Epoch: "e2", Weight: 1},
		},
	}
	rule, err := pm.buildStagedRule(item, nil)
	if err != nil {
		t.Fatalf("buildStagedRule failed: %v", err)
	}
	pm.publishRule(rule)

	sendEcho := func(payload string) {
		t.Helper()
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", listenPort), 3*time.Second)
		if err != nil {
			t.Fatalf("dial inbound failed: %v", err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Write([]byte(payload)); err != nil {
			t.Fatalf("write failed: %v", err)
		}
		buf := make([]byte, len(payload))
		if _, err := io.ReadFull(c, buf); err != nil {
			t.Fatalf("read echo (%s) failed (hits1=%d hits2=%d): %v", payload, hits1.Load(), hits2.Load(), err)
		}
		if string(buf) != payload {
			t.Fatalf("echo mismatch: got %q want %q", string(buf), payload)
		}
	}

	// 16 connections -> exact 12:4 (3:1) split across real TLS outbound servers
	for i := 0; i < 16; i++ {
		sendEcho(fmt.Sprintf("msg-%02d", i))
	}
	if hits1.Load() != 12 || hits2.Load() != 4 {
		t.Fatalf("expected 12:4 real TLS weighted split, got %d:%d", hits1.Load(), hits2.Load())
	}

	// Kill Outbound #1 -> all subsequent connections automatically fail over to Outbound #2!
	_ = srv1.Close()
	hits2Before := hits2.Load()
	for i := 0; i < 6; i++ {
		sendEcho(fmt.Sprintf("failover-%02d", i))
	}
	if hits2.Load()-hits2Before != 6 {
		t.Fatalf("expected all 6 failover connections routed to outbound #2, got delta=%d", hits2.Load()-hits2Before)
	}
}
