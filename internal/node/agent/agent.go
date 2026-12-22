package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"sync"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/lifecycle"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

type NodeConfig struct {
	PoolSize            int
	ForceUDPStream      bool
	DisablePrewarm      bool
	TLSSmuxV2           bool
	UserUDPBufferBytes  int64
	TrustPrivateNetwork bool
	RemoteTerminal      bool
	RemoteUpdate        bool
	ReleasePublicKey    string
	DestinationPolicy   forwarder.DestinationPolicy
	Token               string
	MasterURL           string
	WSPort              int
	PublicAddr          string
	TunnelType          string
	IsOutbound          bool
	Version             string
	StateDir            string
	RustQUIC            *tunnel.RustQUIC
}

type Agent struct {
	authTiming       diagnostics.Timing
	observation      observationSampler
	identity         *tunnel.Identity
	security         *tunnel.ServerSecurity
	cfg              NodeConfig
	conn             *websocket.Conn
	writeMu          sync.Mutex
	portMgr          *PortManager
	ruleControl      *ruleControl
	quicServer       *tunnel.QUICTunnelServer
	tlsServer        *tunnel.TLSTunnelServer
	stopChan         chan struct{}
	ctx              context.Context
	cancel           context.CancelFunc
	stopOnce         sync.Once
	authenticated    bool
	bootID           string
	serverMu         sync.Mutex
	outboundMu       sync.RWMutex
	outbound         *outboundRuntime
	outboundRetiring map[*outboundRuntime]bool
	outboundCleanup  *lifecycle.CloseQueue
	outboundStopped  bool
	trafficMu        sync.Mutex
	traffic          *trafficJournal
	trafficErr       error
	trafficWG        sync.WaitGroup
	restart          chan struct{}
	updateMu         sync.Mutex
	maintenance      *protocol.NodeMaintenance
}

func NewAgent(cfg NodeConfig) *Agent {
	boot := make([]byte, 16)
	if _, err := rand.Read(boot); err != nil {
		panic(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	identity := tunnel.NewIdentity()
	security := tunnel.NewServerSecurity(identity)
	security.AllowPlaintext = cfg.TrustPrivateNetwork
	manager := NewPortManager()
	if cfg.UserUDPBufferBytes < 0 {
		panic("user UDP buffer budget must be positive")
	}
	if cfg.UserUDPBufferBytes > 0 {
		manager.userUDPBufferBytes = cfg.UserUDPBufferBytes
	}
	if cfg.PoolSize > 0 {
		manager.poolSize = cfg.PoolSize
	}
	manager.clientOptions = tunnel.ClientOptions{
		ForceUDPStream: cfg.ForceUDPStream, DisablePrewarm: cfg.DisablePrewarm,
		TLSSmuxV2: cfg.TLSSmuxV2, RustQUIC: cfg.RustQUIC,
	}
	manager.identity = identity
	manager.trustPrivateNetwork = cfg.TrustPrivateNetwork
	manager.destinationPolicy = cfg.DestinationPolicy
	if endpoint, err := url.Parse(cfg.MasterURL); err == nil {
		manager.masterHost = endpoint.Hostname()
	}
	var directory string
	var journalErr error
	var journal *trafficJournal
	if cfg.StateDir != "" || cfg.MasterURL == "" {
		directory, journalErr = trafficDirectory(cfg)
		if journalErr == nil {
			journal, journalErr = openTrafficJournal(directory)
		}
	}
	a := &Agent{
		identity: identity, security: security,
		traffic: journal, trafficErr: journalErr,
		cfg: cfg, bootID: hex.EncodeToString(boot), ctx: ctx, cancel: cancel,
		portMgr:  manager,
		stopChan: make(chan struct{}),
		restart:  make(chan struct{}),
	}
	manager.trafficAdmission = func() bool {
		j := a.journal()
		return j != nil && j.allowNewTraffic()
	}
	a.ruleControl = newRuleControl(a)
	a.maintenance = maintenanceCapabilities(cfg)
	security.DialRelay = a.dialRelay
	return a
}

func (a *Agent) journal() *trafficJournal {
	a.trafficMu.Lock()
	defer a.trafficMu.Unlock()
	return a.traffic
}

func (a *Agent) RestartRequested() <-chan struct{} { return a.restart }

// Start 启动节点代理并进入自动重连循环
func (a *Agent) Start() {
	if a.trafficErr != nil {
		logrus.WithError(a.trafficErr).Error("无法打开流量持久化状态，节点未启动转发")
		return
	}
	a.startObservations()
	a.serverMu.Lock()
	select {
	case <-a.stopChan:
		a.serverMu.Unlock()
		return
	default:
	}
	a.trafficWG.Add(1)
	go func() {
		defer a.trafficWG.Done()
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-a.stopChan:
				return
			case <-ticker.C:
				a.checkpointTraffic()
			}
		}
	}()
	a.serverMu.Unlock()
	backoff := time.Second

	for {
		select {
		case <-a.stopChan:
			return
		default:
		}

		err := a.connectAndRun()
		if err != nil {
			if a.authenticated {
				backoff = time.Second
			}
			logrus.Warnf("节点连接异常: %v，将在 %v 后重试...", err, backoff)
			select {
			case <-a.stopChan:
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		} else {
			backoff = time.Second
			select {
			case <-a.stopChan:
				return
			case <-time.After(1 * time.Second):
			}
		}
	}
}

func (a *Agent) Stop() {
	a.stopOnce.Do(func() {
		close(a.stopChan)
		a.cancel()
		a.writeMu.Lock()
		if a.conn != nil {
			_ = a.conn.Close()
		}
		a.writeMu.Unlock()
		a.serverMu.Lock()
		var closing sync.WaitGroup
		startClose := func(fn func()) { closing.Add(1); go func() { defer closing.Done(); fn() }() }
		if a.quicServer != nil {
			startClose(func() { _ = a.quicServer.Close() })
		}
		if a.tlsServer != nil {
			startClose(func() { _ = a.tlsServer.Close() })
		}
		startClose(a.portMgr.CloseAll)
		startClose(a.security.Close)
		startClose(a.finishOutbound)
		a.serverMu.Unlock()
		closing.Wait()
		if a.ruleControl != nil {
			<-a.ruleControl.done
		}
		a.trafficWG.Wait()
		if j := a.journal(); j != nil {
			a.checkpointTraffic()
			_ = j.close()
		}
	})
}

func (a *Agent) startOutboundServers() error {
	a.serverMu.Lock()
	defer a.serverMu.Unlock()
	if err := a.ctx.Err(); err != nil {
		return err
	}
	if !a.cfg.IsOutbound || a.cfg.WSPort <= 0 {
		return nil
	}
	dial := a.dialOutbound

	if a.quicServer == nil {
		server := tunnel.NewQUICTunnelServer(a.cfg.WSPort, dial)
		if err := server.SetSecurity(a.security); err != nil {
			return err
		}
		if err := server.SetRustQUIC(a.cfg.RustQUIC); err != nil {
			return err
		}
		if err := server.Start(); err != nil {
			return fmt.Errorf("start QUIC tunnel: %w", err)
		}
		a.quicServer = server
	}
	if a.tlsServer == nil {
		server := tunnel.NewTLSTunnelServer(a.cfg.WSPort, dial)
		if err := server.SetSecurity(a.security); err != nil {
			return err
		}
		if a.cfg.TLSSmuxV2 {
			if err := server.EnableTLSSmuxV2(); err != nil {
				return err
			}
		}
		if err := server.Start(); err != nil {
			return fmt.Errorf("start TLS tunnel: %w", err)
		}
		a.tlsServer = server
	}
	return nil
}
