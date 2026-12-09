package forwarder

import (
	"context"
	"errors"
	"net"
	"net/url"
	"hyperrelay/pkg/resource"
	"strconv"
	"strings"
	"time"

	"github.com/daeuniverse/outbound/dialer"
	_ "github.com/daeuniverse/outbound/dialer/http"
	_ "github.com/daeuniverse/outbound/dialer/shadowsocks"
	_ "github.com/daeuniverse/outbound/dialer/socks"
	_ "github.com/daeuniverse/outbound/dialer/trojan"
	_ "github.com/daeuniverse/outbound/dialer/tuic"
	"github.com/daeuniverse/outbound/netproxy"
	softwindDirect "github.com/daeuniverse/outbound/protocol/direct"
	_ "github.com/daeuniverse/outbound/protocol/http"
	_ "github.com/daeuniverse/outbound/protocol/shadowsocks"
	_ "github.com/daeuniverse/outbound/protocol/socks5"
	_ "github.com/daeuniverse/outbound/protocol/trojanc"
	_ "github.com/daeuniverse/outbound/protocol/tuic"
)

// DialFunc 统一网络拨号器函数签名
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// NetproxyConnWrapper 将 netproxy.Conn 包装成完整的标准 net.Conn
type NetproxyConnWrapper struct {
	netproxy.Conn
	localAddr  net.Addr
	remoteAddr net.Addr
}

func (w *NetproxyConnWrapper) LocalAddr() net.Addr {
	if w.localAddr != nil {
		return w.localAddr
	}
	return &net.TCPAddr{IP: net.IPv4zero, Port: 0}
}

func (w *NetproxyConnWrapper) RemoteAddr() net.Addr {
	if w.remoteAddr != nil {
		return w.remoteAddr
	}
	return &net.TCPAddr{IP: net.IPv4zero, Port: 0}
}

// OutboundManager 出站代理协议管理器 (基于 daeuniverse/outbound 深度定制)
type OutboundManager struct {
	directDialer netproxy.Dialer
}

var (
	defaultOutboundManager *OutboundManager
)

func init() {
	softwindDirect.InitDirectDialers("")
	direct, _ := dialer.NewDirectDialer(&dialer.ExtraOption{}, false)
	defaultOutboundManager = &OutboundManager{
		directDialer: direct,
	}
}

type OutboundDialer struct {
	Dial  DialFunc
	Close func() error
}

var ErrInvalidOutbound = errors.New("invalid outbound configuration")
var ErrOutboundNetwork = errors.New("outbound protocol does not support this network")

type outboundError struct{ cause error }

func (e outboundError) Error() string { return "outbound connection failed" }
func (e outboundError) Unwrap() error { return e.cause }
func (e outboundError) Timeout() bool { var n net.Error; return errors.As(e.cause, &n) && n.Timeout() }

func OutboundFamily(kind, link string) (string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	link = strings.TrimSpace(link)
	if link == "" || strings.EqualFold(link, "direct") {
		if kind != "" && kind != "direct" {
			return "", ErrInvalidOutbound
		}
		return "direct", nil
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", ErrInvalidOutbound
	}
	family := ""
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		family = "http"
		if port := u.Port(); port != "" {
			value, err := strconv.Atoi(port)
			if err != nil || value < 1 || value > 65535 {
				return "", ErrInvalidOutbound
			}
		}
		if u.Hostname() == "" || u.RawQuery != "" || (u.Path != "" && u.Path != "/") {
			return "", ErrInvalidOutbound
		}
	case "socks", "socks5":
		family = "socks5"
	case "ss", "shadowsocks":
		family = "shadowsocks"
	case "trojan", "trojan-go":
		family = "trojan"
	case "tuic":
		family = "tuic"
	default:
		return "", ErrInvalidOutbound
	}
	aliases := map[string]string{"ss": "shadowsocks", "socks": "socks5", "https": "http", "trojan-go": "trojan"}
	if canonical, ok := aliases[kind]; ok {
		kind = canonical
	}
	if kind != "" && kind != family {
		return "", ErrInvalidOutbound
	}
	return family, nil
}
func OutboundSupportsNetwork(kind, link, network string) bool {
	family, err := OutboundFamily(kind, link)
	return err == nil && (network == "tcp" || (network == "udp" && family != "http"))
}
func NewOutboundDialer(kind, link string) (*OutboundDialer, error) {
	link = strings.TrimSpace(link)
	family, err := OutboundFamily(kind, link)
	if err != nil {
		return nil, err
	}
	if family == "direct" {
		return &OutboundDialer{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		}, Close: func() error { return nil }}, nil
	}
	if family == "http" {
		proxy, err := url.Parse(link)
		if err != nil {
			return nil, ErrInvalidOutbound
		}
		proxy.Scheme = strings.ToLower(proxy.Scheme)
		owner := newProviderOwner(resource.ProcessProviderPhysical(), resource.DefaultSingleProviderPhysicalLimit)
		dialBase := func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := owner.dial(ctx, defaultOutboundManager.directDialer, network, addr)
			if err != nil {
				return nil, err
			}
			if complete, ok := raw.(net.Conn); ok {
				return complete, nil
			}
			return &NetproxyConnWrapper{Conn: raw}, nil
		}
		return &OutboundDialer{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" {
				return nil, ErrOutboundNetwork
			}
			conn, err := dialHTTPProxy(ctx, dialBase, proxy, addr)
			if err != nil {
				return nil, outboundError{err}
			}
			return conn, nil
		}, Close: owner.Close}, nil
	}
	owner := newProviderOwner(resource.ProcessProviderPhysical(), resource.DefaultSingleProviderPhysicalLimit)
	provider, _, err := dialer.NewNetproxyDialerFromLink(guardedProxyBase{base: defaultOutboundManager.directDialer, owner: owner}, &dialer.ExtraOption{TlsImplementation: "tls"}, link)
	if err != nil {
		owner.Close()
		return nil, ErrInvalidOutbound
	}
	closeProvider := ownedProviderClose(owner, provider)

	return &OutboundDialer{Close: closeProvider, Dial: func(parent context.Context, network, addr string) (net.Conn, error) {
		if !OutboundSupportsNetwork(kind, link, network) {
			return nil, ErrOutboundNetwork
		}
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		attempt := &proxyAttempt{}
		ctx = context.WithValue(ctx, proxyAttemptKey{}, attempt)
		conn, err := provider.DialContext(ctx, network, addr)
		clearDeadline := false
		if err == nil && network == "tcp" {
			if deadline, ok := ctx.Deadline(); ok {
				_ = conn.SetDeadline(deadline)
				clearDeadline = true
			}
			_, err = conn.Write(nil) // Complete deferred TCP protocol headers within dial lifetime.
		}
		cleanupErr := attempt.finish()
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err == nil {
			err = cleanupErr
		}
		if err != nil {
			if conn != nil {
				conn.Close()
			}
			return nil, outboundError{err}
		}
		if clearDeadline {
			if err = conn.SetDeadline(time.Time{}); err != nil {
				conn.Close()
				return nil, outboundError{err}
			}
		}
		if complete, ok := conn.(net.Conn); ok {
			return complete, nil
		}
		return &NetproxyConnWrapper{Conn: conn}, nil
	}}, nil
}

// Compatibility helper. Configuration owners should retain NewOutboundDialer
// and close it when replacing their configuration.
func GetDialerFromLink(link string) (DialFunc, error) {
	out, err := NewOutboundDialer("", link)
	if err != nil {
		return nil, err
	}
	return out.Dial, nil
}

// DialContext 通过指定 Outbound 链接或直连发起网络连接
func DialContext(ctx context.Context, proxyLink, network, addr string) (net.Conn, error) {
	dialFn, err := GetDialerFromLink(proxyLink)
	if err != nil {
		return nil, err
	}
	return dialFn(ctx, network, addr)
}

func (w *NetproxyConnWrapper) CloseWrite() error {
	if half, ok := w.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return errors.New("outbound connection does not support half-close")
}
