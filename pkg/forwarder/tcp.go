package forwarder

import (
	"fmt"
	"github.com/pires/go-proxyproto"
	"github.com/sirupsen/logrus"
	"net"
	"hyperrelay/pkg/resource"
	"sync"
)

// TCPForwarder is the legacy listening adapter; StreamEngine owns its business work.
type TCPForwarder struct {
	*StreamEngine
	listenPort          int
	listener            net.Listener
	listenerWork        *resource.Lease
	acceptProxyProtocol int
	acceptWG            sync.WaitGroup
	closeOnce           sync.Once
	closeErr            error
}

func NewTCPForwarder(ruleID uint, listenPort int, targetAddr string) *TCPForwarder {
	return NewTCPForwarderWithDialer(ruleID, listenPort, targetAddr, nil)
}

func NewTCPForwarderWithDialer(ruleID uint, listenPort int, targetAddr string, dialer DialFunc) *TCPForwarder {
	return NewTCPForwarderWithLimits(ruleID, listenPort, targetAddr, dialer, 0, 0, 0)
}

func NewTCPForwarderWithLimits(ruleID uint, listenPort int, targetAddr string, dialer DialFunc, maxConn int64, maxIPs int, speedLimitBps int64) *TCPForwarder {
	return NewTCPForwarderWithAllOptions(ruleID, listenPort, targetAddr, dialer, maxConn, maxIPs, speedLimitBps, nil, 0, 0)
}

func NewTCPForwarderWithAllOptions(
	ruleID uint,
	listenPort int,
	targetAddr string,
	dialer DialFunc,
	maxConn int64,
	maxIPs int,
	speedLimitBps int64,
	lb *LoadBalancer,
	acceptProxyProtocol int,
	proxyProtocol int,
) *TCPForwarder {

	return &TCPForwarder{
		StreamEngine: NewStreamEngine(StreamEngineConfig{RuleID: ruleID, TargetAddr: targetAddr, Dialer: dialer, Policy: NewRulePolicy(maxConn, maxIPs, speedLimitBps, nil), LoadBalancer: lb, ProxyProtocol: proxyProtocol}),
		listenPort:   listenPort, acceptProxyProtocol: acceptProxyProtocol,
	}
}

func (f *TCPForwarder) Start(onTraffic func(ruleID uint, delta uint64)) error {
	work, err := resource.AcquireListener()
	if err != nil {
		return err
	}
	addr := fmt.Sprintf(":%d", f.listenPort)
	baseListener, err := net.Listen("tcp", addr)
	if err != nil {
		work.Release()
		return err
	}
	f.listenerWork = work
	f.serve(baseListener, onTraffic)
	return nil
}

func (f *TCPForwarder) serve(baseListener net.Listener, onTraffic func(uint, uint64)) {
	var l net.Listener = baseListener
	if f.acceptProxyProtocol == 1 {
		l = &proxyproto.Listener{Listener: baseListener}
		logrus.Infof("[TCP] 规则 #%d 开启接受 Proxy Protocol (TCP)", f.ruleID)
	}
	f.listener = l

	targetDesc := f.targetAddr
	if f.lb != nil && len(f.lb.Targets()) > 0 {
		targetDesc = fmt.Sprintf("%v (策略: %s)", f.lb.Targets(), f.lb.Policy())
	}
	logrus.Infof("[TCP] 规则 #%d 监听已开启: 0.0.0.0:%d -> %s", f.ruleID, f.listenPort, targetDesc)

	f.acceptWG.Add(1)
	go func() {
		defer f.acceptWG.Done()
		for {
			clientConn, err := l.Accept()
			if err != nil {
				if f.closed.Load() {
					break
				}
				continue
			}
			f.StreamEngine.Admit(clientConn, onTraffic)
		}
	}()

}

func (f *TCPForwarder) Close() error {
	f.closeOnce.Do(func() {
		defer f.listenerWork.Release()
		f.StreamEngine.StopAdmission()
		if f.listener != nil {
			f.closeErr = f.listener.Close()
		}
		_ = f.StreamEngine.Close()
		f.acceptWG.Wait()
	})
	return f.closeErr
}
