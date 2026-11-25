package agent

import (
	"context"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
)

// Test real forwarding, not just registry visibility: a fully constructed
// candidate must not dial or bill anything before the fenced commit.
func TestRF02PreparedListenersCannotForward(t *testing.T) {
	for _, network := range []string{"tcp", "udp", "all"} {
		t.Run(network, func(t *testing.T) {
			pm := NewPortManager()
			pm.directDial = (&net.Dialer{}).DialContext
			defer pm.CloseAll()
			item := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), Protocol: network, TargetHost: "127.0.0.1", TargetPort: 9}
			var dials atomic.Int32
			// Observe destination traffic with real local sockets, for both networks.
			tcp, udp := policyListenerPair(t, "127.0.0.1", "4")
			defer tcp.Close()
			item.TargetPort = tcp.Addr().(*net.TCPAddr).Port
			defer udp.Close()
			go func() {
				for {
					c, e := tcp.Accept()
					if e != nil {
						return
					}
					dials.Add(1)
					c.Close()
				}
			}()
			go func() {
				b := make([]byte, 32)
				for {
					_, _, e := udp.ReadFromUDP(b)
					if e != nil {
						return
					}
					dials.Add(1)
				}
			}()
			r, e := pm.buildStagedRule(item, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer r.close()
			addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(item.ListenPort))
			if network != "udp" {
				if c, e := net.DialTimeout("tcp4", addr, time.Second); e == nil {
					c.Write([]byte("inert"))
					c.Close()
				}
			}
			if network != "tcp" {
				c, e := net.Dial("udp4", addr)
				if e != nil {
					t.Fatal(e)
				}
				c.Write([]byte("inert"))
				c.Close()
			}
			time.Sleep(80 * time.Millisecond)
			if dials.Load() != 0 || len(pm.CollectTrafficReports()) != 0 {
				t.Fatal("uncommitted listener forwarded business")
			}
			r.activate()
			if network != "udp" {
				c, e := net.DialTimeout("tcp4", addr, time.Second)
				if e != nil {
					t.Fatal(e)
				}
				c.Write([]byte("live"))
				c.Close()
			}
			if network != "tcp" {
				c, e := net.Dial("udp4", addr)
				if e != nil {
					t.Fatal(e)
				}
				c.Write([]byte("live"))
				c.Close()
			}
			deadline := time.Now().Add(time.Second)
			for dials.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if dials.Load() == 0 {
				t.Fatal("committed listener did not forward")
			}
		})
	}
}

func TestRF02SamePortUpdateRetainsSocketsAndStopsOldGeneration(t *testing.T) {
	pm := NewPortManager()
	defer pm.CloseAll()
	item := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), Protocol: "all", TargetHost: "127.0.0.1", TargetPort: 9}
	if r := pm.SyncRules([]protocol.RuleItem{item})[0]; r.State != "running" {
		t.Fatal(r)
	}
	old := pm.rules[1]
	before := append([]*forwarder.ListenerLease(nil), old.listeners...)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	old.outboundClose = func() error { close(entered); <-release; return nil }
	item.TargetPort = 10
	done := make(chan []protocol.RuleApplyResult, 1)
	go func() { done <- pm.SyncRules([]protocol.RuleItem{item}) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("retirement did not start")
	}
	// Real socket ownership stays with the manager throughout the close gap.
	for _, network := range []string{"tcp", "udp"} {
		c, e := net.ListenPacket("udp", net.JoinHostPort("", strconv.Itoa(item.ListenPort)))
		if network == "tcp" {
			if c != nil {
				c.Close()
			}
			l, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(item.ListenPort)))
			if err == nil {
				l.Close()
				t.Fatal("TCP socket rebound in handoff gap")
			}
		} else if e == nil {
			c.Close()
			t.Fatal("UDP socket rebound in handoff gap")
		}
	}
	select {
	case <-done:
		t.Fatal("unreclaimed generation acknowledged")
	default:
	}
	unblock()
	select {
	case rows := <-done:
		if rows[0].State != "running" {
			t.Fatal(rows)
		}
	case <-time.After(time.Second):
		t.Fatal("handoff did not finish")
	}
	current := pm.rules[1]
	for i, l := range current.listeners {
		if !l.SameSocket(before[i]) {
			t.Fatal("compatible update rebuilt physical socket")
		}
	}
	if current.instance == old.instance {
		t.Fatal("update reused old rule runtime")
	}
	// A second rule may not steal a manager-owned socket.
	other := item
	other.ID = 2
	rows := pm.SyncRules([]protocol.RuleItem{item, other})
	if rows[1].State != "failed" || pm.rules[1] != current {
		t.Fatal("port conflict replaced the active owner", rows)
	}
}

func TestRF02MixedRuleStopsUDPWhileTCPCloseWaits(t *testing.T) {
	pm := NewPortManager()
	defer pm.CloseAll()
	item := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), Protocol: "all", TargetHost: "127.0.0.1", TargetPort: 9}
	if pm.SyncRules([]protocol.RuleItem{item})[0].State != "running" {
		t.Fatal("initial rule failed")
	}
	r := pm.rules[1]
	// Hold a real TCP handler in a dialer that ignores cancellation. UDP must
	// stop admission without waiting for this third-party operation to return.
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	// Use a controlled forwarder in place of the already stopped TCP engine.
	r.tcp.Close()
	r.tcp = forwarder.NewTCPForwarderWithDialer(1, policyFreePort(t), "127.0.0.1:9", func(context.Context, string, string) (net.Conn, error) {
		close(entered)
		<-release
		return nil, net.ErrClosed
	})
	lease, e := r.tcp.PrepareListener(pm.listeners, nil)
	if e != nil {
		t.Fatal(e)
	}
	r.listeners = append(r.listeners, lease)
	lease.Activate()
	c, e := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(lease.Addr().(*net.TCPAddr).Port)))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	<-entered
	done := make(chan struct{})
	go func() { pm.SyncRules(nil); close(done) }()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		stats, _ := pm.diagnosticRules()
		if len(stats) == 1 && stats[0].State == "stopping" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	// No need to wait two seconds to verify threshold classification.
	stopped := time.Now().Add(-3 * time.Second)
	r.stoppedAt.Store(&stopped)
	stats, total := pm.diagnosticRules()
	if total != 1 || stats[0].State != "reclaim_pending" {
		t.Fatal(stats, total)
	}
	if _, e := r.listeners[1].WriteToUDP([]byte("late"), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}); e == nil {
		t.Fatal("stopping UDP generation remained writable")
	}
	select {
	case <-done:
		t.Fatal("TCP worker was not joined")
	default:
	}
	unblock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("rule did not reclaim")
	}
	_, total = pm.diagnosticRules()
	if total != 0 {
		t.Fatal("reclaimed instance remained observable")
	}
}
