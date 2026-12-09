package tunnel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ErrTunnelAuthorization = errors.New("tunnel identity or authorization rejected")

const maxUnauthTransports int64 = 64

type unauthTransportGate struct {
	active atomic.Int64
}

func (g *unauthTransportGate) begin(timeout time.Duration, closeConn func()) (markAuthed func(), release func(), ok bool) {
	for {
		cur := g.active.Load()
		if cur >= maxUnauthTransports {
			return nil, nil, false
		}
		if g.active.CompareAndSwap(cur, cur+1) {
			break
		}
	}
	var mu sync.Mutex
	released := false
	var timer *time.Timer
	finish := func() {
		mu.Lock()
		if released {
			mu.Unlock()
			return
		}
		released = true
		t := timer
		mu.Unlock()
		if t != nil {
			t.Stop()
		}
		g.active.Add(-1)
	}
	mu.Lock()
	timer = time.AfterFunc(timeout, func() {
		mu.Lock()
		if released {
			mu.Unlock()
			return
		}
		released = true
		mu.Unlock()
		g.active.Add(-1)
		closeConn()
	})
	mu.Unlock()
	return finish, finish, true
}

type Identity struct {
	private  ed25519.PrivateKey
	public   ed25519.PublicKey
	certOnce sync.Once
	cert     tls.Certificate
	certErr  error
}

func NewIdentity() *Identity {
	pub, private, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		panic(e)
	}
	return &Identity{private: private, public: pub}
}
func (i *Identity) PublicKey() string { return base64.RawStdEncoding.EncodeToString(i.public) }
func ParsePublicKey(value string) (ed25519.PublicKey, error) {
	data, e := base64.RawStdEncoding.Strict().DecodeString(value)
	if e != nil || len(data) != ed25519.PublicKeySize {
		return nil, ErrTunnelAuthorization
	}
	return ed25519.PublicKey(data), nil
}
func (i *Identity) certificate() (tls.Certificate, error) {
	i.certOnce.Do(func() {
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
		if e != nil {
			i.certErr = e
			return
		}
		template := x509.Certificate{
			SerialNumber: serial,
			Subject:      pkix.Name{CommonName: "hyperrelay-node"},
			NotBefore:    time.Now().Add(-time.Minute),
			NotAfter:     time.Now().Add(365 * 24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}
		der, e := x509.CreateCertificate(rand.Reader, &template, &template, i.public, i.private)
		if e != nil {
			i.certErr = e
			return
		}
		i.cert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: i.private}
	})
	return i.cert, i.certErr
}
func (i *Identity) TLSConfig() (*tls.Config, error) {
	cert, e := i.certificate()
	if e != nil {
		return nil, e
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.RequestClientCert,
		Certificates: []tls.Certificate{cert},
	}, nil
}
func verifyPeerLeafCert(state tls.ConnectionState) (string, bool) {
	if len(state.PeerCertificates) == 0 {
		return "", false
	}
	leaf := state.PeerCertificates[0]
	key, ok := leaf.PublicKey.(ed25519.PublicKey)
	now := time.Now()
	if !ok || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return "", false
	}
	if leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
		return "", false
	}
	return base64.RawStdEncoding.EncodeToString(key), true
}

type ClientSecurity struct {
	Identity       *Identity
	Peer           string
	AllowPlaintext bool
	DefaultScope   uint
}
type securityContextKey struct{}
type scopeContextKey struct{}

func WithScope(ctx context.Context, scope uint) context.Context {
	return context.WithValue(ctx, scopeContextKey{}, scope)
}
func scopeFor(ctx context.Context, security *ClientSecurity) uint {
	scope, _ := ctx.Value(scopeContextKey{}).(uint)
	if scope == 0 && security != nil {
		scope = security.DefaultScope
	}
	return scope
}
func clientTLSConfig(ctx context.Context, alpn string) *tls.Config {
	config := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{alpn}}
	security, _ := ctx.Value(securityContextKey{}).(*ClientSecurity)
	if security == nil {
		return config
	} // Ordinary PKI verification for unconfigured callers.
	expected, e := ParsePublicKey(security.Peer)
	if security.Identity != nil {
		if cert, certErr := security.Identity.certificate(); certErr == nil {
			config.Certificates = []tls.Certificate{cert}
		}
	}
	// A custom VerifyConnection replaces DNS/CA verification with the exact node
	// public key delivered over the trusted control channel; verification is mandatory.
	config.InsecureSkipVerify = true
	config.VerifyConnection = func(state tls.ConnectionState) error {
		if e != nil || len(state.PeerCertificates) == 0 {
			return ErrTunnelAuthorization
		}
		leaf := state.PeerCertificates[0]
		key, ok := leaf.PublicKey.(ed25519.PublicKey)
		now := time.Now()
		if !ok || !bytes.Equal(key, expected) || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
			return ErrTunnelAuthorization
		}
		if leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil {
			return ErrTunnelAuthorization
		}
		return nil
	}
	return config
}
func PrivateAddress(address string) bool {
	host, _, e := net.SplitHostPort(address)
	if e != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback())
}
func canonicalTarget(address string) (string, error) {
	host, port, e := net.SplitHostPort(address)
	number, parse := strconv.Atoi(port)
	if e != nil || host == "" || len(host) > 255 || parse != nil || number < 1 || number > 65535 || strings.ContainsAny(host, "/\\ @\t\r\n") {
		return "", ErrTunnelAuthorization
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else {
		host = strings.TrimSuffix(strings.ToLower(host), ".")
		if host == "" {
			return "", ErrTunnelAuthorization
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(number)), nil
}

func CanonicalTarget(address string) (string, error) { return canonicalTarget(address) }
