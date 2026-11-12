package relay

import (
	"bytes"
	"net"
	"hyperrelay/pkg/pool"
	"testing"
	"time"
)

func TestUB03NativeReadyBatchAndStorage(t *testing.T) {
	for _, network := range []string{"udp4", "udp6", "udp"} {
		t.Run(network, func(t *testing.T) {
			host := "127.0.0.1"
			if network != "udp4" {
				host = "::1"
			}
			c, e := net.ListenUDP(network, &net.UDPAddr{IP: net.ParseIP(host)})
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			sender, e := net.DialUDP(network, nil, c.LocalAddr().(*net.UDPAddr))
			if e != nil {
				t.Fatal(e)
			}
			defer sender.Close()
			payloads := [][]byte{nil, []byte("small"), bytes.Repeat([]byte{127}, 65000)}
			n, e := WriteUDPBatch(sender, payloads, nil)
			if e != nil || n != 3 {
				t.Fatal(n, e)
			}
			before := pool.UDPProcessBudget.Used()
			r := NewUDPBatchReader(c)
			defer r.Close()
			c.SetReadDeadline(time.Now().Add(time.Second))
			total := 0
			for total < 3 {
				batch, e := r.Read()
				if e != nil {
					t.Fatal(e)
				}
				for _, p := range batch {
					if !bytes.Equal(p.Data, payloads[total]) {
						t.Fatal("boundary/content", total, len(p.Data))
					}
					total++
				}
				r.Release()
			}
			if pool.UDPProcessBudget.Used() != before {
				t.Fatal("scratch leaked")
			}
			// No additional batch storage can survive the EAGAIN/netpoll wait.
			done := make(chan struct{})
			go func() { defer close(done); r.Read() }()
			time.Sleep(20 * time.Millisecond)
			if pool.UDPProcessBudget.Used() != before {
				t.Error("idle reader retained batch storage")
			}
			c.Close()
			<-done
		})
	}
}

func TestUB03LowBudgetFallsBackToBaselineSlot(t *testing.T) {
	old := pool.UDPProcessBudget
	pool.UDPProcessBudget = pool.NewByteBudget(0)
	defer func() { pool.UDPProcessBudget = old }()
	c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	s, e := net.DialUDP("udp4", nil, c.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.Write([]byte("ok"))
	r := NewUDPBatchReader(c)
	defer r.Close()
	c.SetReadDeadline(time.Now().Add(time.Second))
	p, e := r.Read()
	if e != nil || len(p) != 1 || string(p[0].Data) != "ok" {
		t.Fatal(p, e)
	}
	if pool.UDPProcessBudget.Used() != 0 {
		t.Fatal("exceeded budget")
	}
}

func TestUB03DualStackAndGuardedNativeWrite(t *testing.T) {
	c, e := net.ListenUDP("udp", &net.UDPAddr{})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	for _, host := range []string{"127.0.0.1", "::1"} {
		sender, e := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP(host), Port: c.LocalAddr().(*net.UDPAddr).Port})
		if e != nil {
			t.Fatal(e)
		}
		sender.SetDeadline(time.Now().Add(time.Second))
		sender.Write([]byte(host))
		r := NewUDPBatchReader(c)
		c.SetReadDeadline(time.Now().Add(time.Second))
		p, e := r.Read()
		if e != nil || len(p) != 1 || string(p[0].Data) != host {
			t.Fatal(e)
		}
		n, e := WriteUDPBatch(c, [][]byte{nil, p[0].Data}, p[0].Addr)
		if e != nil || n != 2 {
			t.Fatal(n, e)
		}
		b := make([]byte, 128)
		n, e = sender.Read(b)
		if e != nil || n != 0 {
			t.Fatal(n, e)
		}
		n, e = sender.Read(b)
		if e != nil || string(b[:n]) != host {
			t.Fatal(n, e)
		}
		r.Close()
		sender.Close()
	}
	view, release, e := BorrowIO(c)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	denied := false
	guard := &WorkerIO{Conn: view, Check: func() error {
		if denied {
			return net.ErrClosed
		}
		return nil
	}}
	writer, mode := BatchWriter(guard)
	if NativePacketBatchSupported() && mode != PacketNative {
		t.Fatal(mode)
	}
	denied = true
	if n, e := writer.WritePacketBatch([][]byte{[]byte("denied")}, nil); n != 0 || e != net.ErrClosed {
		t.Fatal("guard bypass", n, e)
	}
}
