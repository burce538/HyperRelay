package forwarder

import (
	"context"
	"github.com/sirupsen/logrus"
	"net"
	"net/netip"
	"hyperrelay/pkg/resource"
	"sync"
	"testing"
	"time"
)

func hp05Managed(t *testing.T, target string, dial DialFunc) (*UDPForwarder, *ListenerLease) {
	t.Helper()
	f, err := NewUDPForwarderWithDialer(990, 0, target, dial)
	if err != nil {
		t.Fatal(err)
	}
	l, err := f.PrepareListener(NewListenerManager(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, l
}

func TestHP05ManagedDispatchBypassesOnlyDuplicateEngineGate(t *testing.T) {
	f, l := hp05Managed(t, udpEchoTarget(t).LocalAddr().String(), nil)
	l.Activate()
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.Addr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	f.packetGate.Lock()
	func() {
		defer f.packetGate.Unlock()
		if _, err := c.Write([]byte("owned")); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 32)
		n, err := c.Read(b)
		if err != nil || string(b[:n]) != "owned" {
			t.Fatal("managed source still needs duplicate gate", n, err)
		}
	}()
}

func TestHP05DirectEngineCloseJoinsManagedCallback(t *testing.T) {
	f, l := hp05Managed(t, "unused:1", func(ctx context.Context, _, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() })
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := leaseRelease(release)
	defer unblock()
	original := l.onPacket
	var once sync.Once
	l.onPacket = func(b []byte, a *net.UDPAddr, local netip.Addr, arrival int64) error {
		once.Do(func() { close(entered) })
		<-release
		return original(b, a, local, arrival)
	}
	l.Activate()
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.Addr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte("pending"))
	leaseWait(t, entered)
	done := make(chan struct{})
	go func() { f.PacketEngine.Close(); close(done) }()
	select {
	case <-done:
		t.Fatal("engine forgot a managed producer")
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	leaseWait(t, done)
	if f.ownedSessions.Load() != 0 || f.Stats().QueuedBufferBytes != 0 {
		t.Fatal("late callback created work after close")
	}
}

func TestHP05BlockedRejectionLogDoesNotHoldSocketOrStop(t *testing.T) {
	b := resource.NewPendingBudget(1, 1, 1)
	hold, err := b.Begin(99)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.End()
	f, l := hp05Managed(t, "unused:1", nil)
	f.pendingBudget = b
	w := &packetBlockedLog{entered: make(chan struct{}), release: make(chan struct{})}
	unblock := leaseRelease(w.release)
	logger := logrus.StandardLogger()
	old, level := logger.Out, logger.GetLevel()
	logger.SetOutput(w)
	logger.SetLevel(logrus.WarnLevel)
	defer func() { unblock(); logger.SetOutput(old); logger.SetLevel(level) }()
	l.Activate()
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.Addr().(*net.UDPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte("denied"))
	leaseWait(t, w.entered)
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	leaseWait(t, done)
	if f.ownedSessions.Load() != 0 || f.Stats().QueuedBufferBytes != 0 || b.Stats().Used != 1 {
		t.Fatal("log retained data ownership or refunded unrelated work")
	}
}
