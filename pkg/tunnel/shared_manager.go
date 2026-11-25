package tunnel

import (
	"encoding/json"
	"fmt"
	"hyperrelay/pkg/resource"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// SharedClientEntry 带有引用计数的共享客户端包装条目
type SharedClientEntry struct {
	client   Client
	refCount int
	key      string
	lastUsed time.Time
}

// SharedManager 全局共享隧道客户端管理器 (按 protocol@serverAddr 复用多路复用连接池)
type SharedManager struct {
	mu       sync.Mutex
	clients  map[string]*SharedClientEntry
	retiring map[*SharedClientEntry]struct{}
}

var GlobalSharedManager = &SharedManager{
	clients: make(map[string]*SharedClientEntry),
}

// AcquireClient 获取或创建指定远端出口的共享 Client 实例，并返回对应的 release 回收函数
func (m *SharedManager) AcquireClient(protocol, serverAddr string, poolSize int, epoch ...string) (Client, func(), error) {
	return m.acquire(protocol, serverAddr, poolSize, nil, ClientOptions{}, epoch...)
}

func (m *SharedManager) AcquireSecureClient(protocol, serverAddr string, poolSize int, security *ClientSecurity, epoch string, options ...ClientOptions) (Client, func(), error) {
	if security == nil || security.Identity == nil {
		return nil, nil, ErrTunnelAuthorization
	}
	if security.DefaultScope != 0 {
		return nil, nil, ErrTunnelAuthorization
	}
	if (strings.EqualFold(protocol, "http") || strings.EqualFold(protocol, "ws")) && (!security.AllowPlaintext || !PrivateAddress(serverAddr)) {
		return nil, nil, ErrTunnelAuthorization
	}
	var opts ClientOptions
	if len(options) > 0 {
		opts = options[0]
	}
	return m.acquire(protocol, serverAddr, poolSize, security, opts, epoch)
}

func (m *SharedManager) acquire(protocol, serverAddr string, poolSize int, security *ClientSecurity, options ClientOptions, epoch ...string) (Client, func(), error) {
	if strings.TrimSpace(serverAddr) == "" {
		return nil, nil, fmt.Errorf("serverAddr cannot be empty")
	}

	if poolSize <= 0 {
		poolSize = DefaultPoolSize
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "tls" || protocol == "smux" {
		protocol = "tls_simple"
	}
	serverAddr = strings.TrimSpace(serverAddr)
	if security != nil {
		snapshot := *security
		security = &snapshot
	}
	key := sharedClientKey(protocol, serverAddr, poolSize, security, options, epoch...)

	m.mu.Lock()
	defer m.mu.Unlock()

	entry, exists := m.clients[key]
	if !exists || entry.client == nil {
		var client Client
		var err error
		if security != nil {
			client, err = NewClientWithOptions(protocol, serverAddr, poolSize, options, security)
		} else {
			client, err = NewClientWithOptions(protocol, serverAddr, poolSize, options)
		}
		if err != nil {
			return nil, nil, err
		}
		entry = &SharedClientEntry{
			client:   client,
			refCount: 0,
			key:      key,
			lastUsed: time.Now(),
		}
		m.clients[key] = entry
		logrus.Debugf("shared tunnel pool created: protocol=%s slots=%d", protocol, poolSize)
	}

	entry.refCount++
	entry.lastUsed = time.Now()

	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			m.mu.Lock()
			if m.clients[key] != entry {
				m.mu.Unlock()
				return // CloseAll already retired this generation.
			}
			entry.refCount--
			entry.lastUsed = time.Now()
			last := entry.refCount == 0
			if last {
				delete(m.clients, key)
				if m.retiring == nil {
					m.retiring = make(map[*SharedClientEntry]struct{})
				}
				m.retiring[entry] = struct{}{}
			}
			m.mu.Unlock()
			if last {
				_ = entry.client.Close()
				m.finishRetiring(entry)
			}
		})
	}

	return entry.client, release, nil
}

// CloseAll 关闭所有当前维护的共享隧道长连接
func (m *SharedManager) CloseAll() {
	m.mu.Lock()
	var entries []*SharedClientEntry
	if m.retiring == nil {
		m.retiring = make(map[*SharedClientEntry]struct{})
	}
	for k, entry := range m.clients {
		if entry.client != nil {
			entries = append(entries, entry)
			entry.refCount = 0
			m.retiring[entry] = struct{}{}
		}
		delete(m.clients, k)
	}
	m.mu.Unlock()
	for _, entry := range entries {
		_ = entry.client.Close()
		m.finishRetiring(entry)
	}
}

func sharedClientKey(protocol, address string, size int, security *ClientSecurity, options ClientOptions, epoch ...string) string {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "tls" || protocol == "smux" {
		protocol = "tls_simple"
	}
	e := ""
	if len(epoch) > 0 {
		e = epoch[0]
	}
	key := struct {
		Protocol, Endpoint, Epoch, Peer, Identity string
		Backend                                   string
		Size                                      int
		ForceStream, Cold, Plain                  bool
		TLSSmuxV2                                 bool `json:",omitempty"`
	}{Protocol: protocol, Endpoint: resource.EndpointPendingPeer("tunnel", address), Epoch: e, Size: size, ForceStream: options.ForceUDPStream, Cold: options.DisablePrewarm}
	key.TLSSmuxV2 = protocol == "tls_simple" && options.TLSSmuxV2
	if protocol == "quic" && options.RustQUIC != nil {
		key.Backend = options.RustQUIC.socket
	}
	if security != nil {
		key.Peer = security.Peer
		key.Identity = security.Identity.PublicKey()
		key.Plain = security.AllowPlaintext
	}
	data, _ := json.Marshal(key)
	return string(data)
}

func (m *SharedManager) finishRetiring(entry *SharedClientEntry) {
	finish := func() { m.mu.Lock(); delete(m.retiring, entry); m.mu.Unlock() }
	if p, ok := entry.client.(*MultiSessionPool); ok && p.nativeBudget != nil {
		select {
		case <-p.nativeBudget.Done():
		default:
			go func() { <-p.nativeBudget.Done(); finish() }()
			return
		}
	}
	finish()
}
