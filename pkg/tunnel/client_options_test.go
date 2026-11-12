package tunnel

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientOptionsColdPoolAndForcedStream(t *testing.T) {
	var dials, datagrams atomic.Int32
	opened := make(chan int, 16)
	p := NewMultiSessionPool("quic", "unused:1", 2, func(_ context.Context, _ string, slot int) (Session, error) {
		dials.Add(1)
		return &rotationDatagramSession{rotationSession: &rotationSession{slot: slot, opened: opened}, supported: true, datagrams: &datagrams}, nil
	}, ClientOptions{DisablePrewarm: true, ForceUDPStream: true})
	defer p.Close()
	select {
	case <-p.warmDone:
	case <-time.After(time.Second):
		t.Fatal("disabled warmup did not finish")
	}
	if dials.Load() != 0 {
		t.Fatal("cold pool dialed before first request")
	}
	c, e := p.OpenPacketStream("127.0.0.1", 1234)
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	if dials.Load() != 1 || datagrams.Load() != 0 || <-opened != 1 {
		t.Fatal("forced stream did not preserve normal slot selection")
	}
	s := p.diagnostics()
	if s.UDPMode != "stream" || s.Prewarm || !s.WarmupFinished || len(s.Slots) != 2 {
		t.Fatal(s)
	}
}

func TestClientOptionsSharedIdentityIncludesConfiguration(t *testing.T) {
	m := &SharedManager{clients: make(map[string]*SharedClientEntry)}
	defer m.CloseAll()
	security := &ClientSecurity{Identity: NewIdentity(), Peer: NewIdentity().PublicKey()}
	acquire := func(size int, force bool) (Client, func()) {
		c, r, e := m.AcquireSecureClient("quic", "127.0.0.1:1", size, security, "boot", ClientOptions{DisablePrewarm: true, ForceUDPStream: force})
		if e != nil {
			t.Fatal(e)
		}
		return c, r
	}
	a, ra := acquire(1, false)
	defer ra()
	b, rb := acquire(2, false)
	defer rb()
	c, rc := acquire(1, true)
	defer rc()
	d, rd := acquire(1, false)
	defer rd()
	if a == b || a == c || a != d || len(m.clients) != 3 {
		t.Fatal("incompatible configurations shared a physical pool")
	}
}
