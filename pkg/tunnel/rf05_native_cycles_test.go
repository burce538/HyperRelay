package tunnel

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/quic-go/quic-go/nativebudget"
)

func waitRF05NativeZero(t *testing.T) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for NativeMemoryDiagnostics().Used != 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	if s := NativeMemoryDiagnostics(); s.Used != 0 || s.Reserved != 0 {
		t.Fatal("native owners retained", s, nativebudget.ClassUsage())
	}
}
func TestRF05NativeFourProtocolDisconnectCycles(t *testing.T) {
	waitRF05NativeZero(t)
	for cycle := 0; cycle < 10; cycle++ {
		for _, kind := range []string{"tls_simple", "http", "ws", "quic"} {
			t.Run(fmt.Sprintf("%s/%d", kind, cycle), func(t *testing.T) {
				identity := NewIdentity()
				security := NewServerSecurity(NewIdentity())
				defer security.Close()
				security.AllowPlaintext = true
				security.Apply(testPolicy(identity, 7))
				var dials atomic.Int32
				address := securityServer(t, kind, security, &dials)
				client := secureClient(t, kind, address, identity, security.Identity.PublicKey())
				for _, udp := range []bool{false, true} {
					c, e := securityOpen(client, 7, udp, 53533)
					if e != nil {
						t.Fatal(e)
					}
					securityEcho(t, c)
					c.Close()
				}
				c, e := securityOpen(client, 7, false, 53533)
				if e != nil {
					t.Fatal(e)
				}
				defer c.Close()
				done := make(chan struct{})
				go func() { var b [1]byte; c.Read(b[:]); close(done) }()
				client.Close()
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Fatal("close failed to interrupt reader")
				}
			})
			waitRF05NativeZero(t)
		}
	}
	s := NativeMemoryDiagnostics()
	t.Logf("RF05_NATIVE_CYCLES cycles=40 native_charged=%d reserved=%d peak=%d pool=%d pool_channel=%d claim=%d budget=%d limit=%d pool_limit=%d physical_limit=%d channel_limit=%d quic_metadata_reserve=%d", s.Used, s.Reserved, s.Peak, unsafe.Sizeof(MultiSessionPool{}), unsafe.Sizeof(poolChannel{}), unsafe.Sizeof(nativebudget.Claim{}), unsafe.Sizeof(nativebudget.Budget{}), s.Limit, nativebudget.PoolLimit, nativebudget.ConnectionLimit, nativebudget.ChannelLimit, quicMetadataReserve)
}
