package forwarder

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"

	"github.com/sirupsen/logrus"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/relay"
	"hyperrelay/pkg/resource"
)

// UDPForwarder owns socket/lease admission; PacketEngine owns business work.
type UDPForwarder struct {
	*PacketEngine
	listenPort int
	proxyV2    bool
	sourceBind bool
	listener   interface {
		WriteToUDP([]byte, *net.UDPAddr) (int, error)
		Close() error
		LocalAddr() net.Addr
	}
	listenerWork *resource.Lease
	socketStats  diagnostics.SocketStats
	readersWG    sync.WaitGroup
	closeOnce    sync.Once
	closeErr     error
}

func NewUDPForwarder(ruleID uint, listenPort int, targetAddrStr string) (*UDPForwarder, error) {
	return NewUDPForwarderWithDialer(ruleID, listenPort, targetAddrStr, nil)
}
func NewUDPForwarderWithDialer(ruleID uint, listenPort int, targetAddrStr string, dialer DialFunc) (*UDPForwarder, error) {
	return &UDPForwarder{PacketEngine: NewPacketEngine(PacketEngineConfig{RuleID: ruleID, TargetAddr: targetAddrStr, Dialer: dialer}), listenPort: listenPort}, nil
}

// EnableProxyProtocolV2 configures outgoing datagram headers before listening.
func (f *UDPForwarder) EnableProxyProtocolV2() {
	f.proxyV2 = true
}

// EnableSourceAddress binds return datagrams to their corresponding ingress address.
func (f *UDPForwarder) EnableSourceAddress() { f.sourceBind = true }

func (f *UDPForwarder) Start(onTraffic func(ruleID uint, delta uint64)) error {
	work, err := resource.AcquireListener()
	if err != nil {
		return err
	}
	addr := &net.UDPAddr{Port: f.listenPort}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		work.Release()
		return err
	}
	var destination atomic.Bool
	if f.proxyV2 || f.sourceBind {
		if err := relay.EnableUDPDestination(conn); err != nil {
			_ = conn.Close()
			work.Release()
			return fmt.Errorf("UDP destination metadata: %w", err)
		}
		destination.Store(true)
	}
	port := uint16(conn.LocalAddr().(*net.UDPAddr).Port)
	if err := f.PacketEngine.attachReturnPath(conn); err != nil {
		_ = conn.Close()
		work.Release()
		return err
	}
	f.listenerWork = work
	// Request larger buffers; the kernel may cap these and still drop packets.
	rErr := conn.SetReadBuffer(16 * 1024 * 1024)
	wErr := conn.SetWriteBuffer(16 * 1024 * 1024)
	f.socketStats = diagnostics.SocketBuffers(conn)
	f.socketStats.ReadSetFailed, f.socketStats.WriteSetFailed = rErr != nil, wErr != nil
	f.listener = conn
	logrus.Infof("[UDP] 规则 #%d 监听已开启: 0.0.0.0:%d -> %s", f.ruleID, f.listenPort, f.targetAddrStr)

	// Two readers share one socket; this does not guarantee cross-core scaling.
	for i := 0; i < 2; i++ {
		f.readersWG.Add(1)
		go func() {
			defer f.readersWG.Done()
			reader := relay.NewUDPBatchReaderWithDestination(conn, &destination)
			defer reader.Close()
			for {
				messages, err := reader.Read()
				if err != nil {
					if f.closed.Load() {
						break
					}
					f.readErrors.Add(1)
					continue
				}

				arrival := packetNow()
				for _, message := range messages {
					f.packetGate.RLock()
					rejected := f.handleDatagram(message.Data, message.Addr, netip.AddrPortFrom(message.Local, port), onTraffic, arrival)
					f.packetGate.RUnlock()
					if rejected != nil {
						f.pendingBudget.ReportRejection(rejected)
					}
				}
				reader.Release()
			}
		}()
	}

	return nil
}

func (f *UDPForwarder) Close() error {
	f.closeOnce.Do(func() {
		defer f.listenerWork.Release()
		f.PacketEngine.StopAdmission()
		if f.listener != nil {
			f.closeErr = f.listener.Close()
		}
		_ = f.PacketEngine.Close()
		f.readersWG.Wait()
	})
	return f.closeErr
}

func (f *UDPForwarder) Stats() UDPStats {
	stats := f.PacketEngine.Stats()
	stats.Socket = f.socketStats
	return stats
}

func (f *UDPForwarder) TryStats(ctx context.Context) (UDPStats, bool) {
	s, ok := f.PacketEngine.TryStats(ctx)
	s.Socket = f.socketStats
	return s, ok
}
