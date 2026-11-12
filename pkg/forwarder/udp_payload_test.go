package forwarder

import (
	"bytes"
	"math/rand"
	"net"
	"sync"
	"testing"
	"time"
)

func TestUDPForwarderMixedPayloads(t *testing.T) {
	echo, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := echo.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteToUDP(buf[:n], addr)
		}
	}()
	fwd, _ := NewUDPForwarder(1, 0, echo.LocalAddr().String())
	if err := fwd.Start(nil); err != nil {
		t.Fatal(err)
	}
	defer fwd.Close()
	port := fwd.listener.LocalAddr().(*net.UDPAddr).Port
	var wg sync.WaitGroup
	for client := 0; client < 3; client++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			rng := rand.New(rand.NewSource(seed))
			lengths := []int{64, 1400, 100, 2000, 60000, 0, 1, 2, 3, 65507}
			for i := 0; i < 20; i++ {
				lengths = append(lengths, rng.Intn(12000))
			}
			buf := make([]byte, 65535)
			for _, size := range lengths {
				payload := make([]byte, size)
				_, _ = rng.Read(payload)
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				if _, err := conn.Write(payload); err != nil {
					t.Error(err)
					return
				}
				n, err := conn.Read(buf)
				if err != nil {
					t.Error(err)
					return
				}
				if n != size || !bytes.Equal(buf[:n], payload) {
					t.Errorf("client %d: payload length=%d received=%d, content mismatch", seed, size, n)
					return
				}
			}
		}(int64(client + 1))
	}
	wg.Wait()
}
