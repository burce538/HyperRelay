package forwarder

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync/atomic"
	"testing"
	"time"

	proxyproto "github.com/pires/go-proxyproto"
)

func startTaggedEchoServer(t *testing.T, tag string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo %s: %v", tag, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 4096)
				n, err := conn.Read(buf)
				if err != nil || n == 0 {
					return
				}
				_, _ = conn.Write([]byte(tag + ":" + string(buf[:n])))
			}(c)
		}
	}()
	return ln.Addr().String()
}

func reserveFreeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func makeCustomCertPEM(t *testing.T, dnsName string) (certPEM, keyPEM string, pool *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(42),
		Subject:               pkix.Name{CommonName: dnsName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{dnsName},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	certBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(certBytes)
	return string(certBytes), string(keyBytes), pool
}

func TestTLSInbound_SharedPortMultiSNI_DynamicCert_And_HotReload(t *testing.T) {
	backendA := startTaggedEchoServer(t, "BACKEND_A")
	backendB := startTaggedEchoServer(t, "BACKEND_B")
	backendW := startTaggedEchoServer(t, "BACKEND_WILD")
	port := reserveFreeTCPPort(t)

	lm := NewListenerManager()
	var bytesA, bytesB, bytesW atomic.Uint64

	dialDirect := func(target string) *StreamEngine {
		return NewStreamEngine(StreamEngineConfig{
			RuleID:     1,
			TargetAddr: target,
			Policy:     NewRulePolicy(0, 0, 0, nil),
		})
	}
	engA := dialDirect(backendA)
	engB := dialDirect(backendB)
	engW := dialDirect(backendW)
	t.Cleanup(func() {
		_ = engA.Close()
		_ = engB.Close()
		_ = engW.Close()
	})

	// Rule A: dynamic self-signed cert for baidu.com + ALPN http/1.1 (Nyanpass / soga force_close_ssl=true scenario)
	leaseA, err := lm.PrepareTLS(port, true, 0, []TLSInboundRouteSpec{
		{SNI: "baidu.com", ALPN: []string{"http/1.1"}},
	}, engA, func(_ uint, d uint64) { bytesA.Add(d) })
	if err != nil {
		t.Fatalf("PrepareTLS A: %v", err)
	}
	t.Cleanup(func() { _ = leaseA.Close() })
	leaseA.Activate()

	// Rule B: custom verified cert for custom.example.com + ALPN h2 sharing the EXACT same port
	customCert, customKey, customPool := makeCustomCertPEM(t, "custom.example.com")
	leaseB, err := lm.PrepareTLS(port, true, 0, []TLSInboundRouteSpec{
		{SNI: "custom.example.com", ALPN: []string{"h2"}, Cert: customCert, Key: customKey},
	}, engB, func(_ uint, d uint64) { bytesB.Add(d) })
	if err != nil {
		t.Fatalf("PrepareTLS B on shared port: %v", err)
	}
	leaseB.Activate()

	// Rule W: wildcard *.wild.test on the EXACT same port
	leaseW, err := lm.PrepareTLS(port, true, 0, []TLSInboundRouteSpec{
		{SNI: "*.wild.test"},
	}, engW, func(_ uint, d uint64) { bytesW.Add(d) })
	if err != nil {
		t.Fatalf("PrepareTLS W on shared port: %v", err)
	}
	t.Cleanup(func() { _ = leaseW.Close() })
	leaseW.Activate()

	// Duplicate SNI on same port must be rejected
	if _, err := lm.PrepareTLS(port, true, 0, []TLSInboundRouteSpec{{SNI: "baidu.com"}}, engA, nil); err == nil {
		t.Fatalf("expected duplicate SNI error on shared port")
	}
	// Plain TCP lease on same port must be rejected
	if _, err := lm.Prepare("tcp", port, true); err == nil {
		t.Fatalf("expected plain TCP conflict on TLS-mux port")
	}

	dialTLS := func(sni string, alpn []string, cfg *tls.Config) (string, string, error) {
		if cfg == nil {
			cfg = &tls.Config{ServerName: sni, InsecureSkipVerify: true, NextProtos: alpn}
		}
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", port), cfg)
		if err != nil {
			return "", "", err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := conn.Write([]byte("TROJAN_PLAINTEXT_PAYLOAD")); err != nil {
			return "", "", err
		}
		buf := make([]byte, 256)
		n, err := conn.Read(buf)
		if err != nil && err != io.EOF {
			return "", "", err
		}
		return string(buf[:n]), conn.ConnectionState().NegotiatedProtocol, nil
	}

	// 1. Rule A (dynamic self-signed, SNI=baidu.com, ALPN=http/1.1) -> decrypted plaintext hits BACKEND_A
	resp, negProto, err := dialTLS("baidu.com", []string{"http/1.1"}, nil)
	if err != nil {
		t.Fatalf("dial baidu.com failed: %v", err)
	}
	if resp != "BACKEND_A:TROJAN_PLAINTEXT_PAYLOAD" || negProto != "http/1.1" {
		t.Fatalf("unexpected Rule A result: resp=%q alpn=%q", resp, negProto)
	}
	if bytesA.Load() == 0 {
		t.Fatalf("expected traffic accounted on Rule A")
	}

	// 2. Rule B (custom cert verified strictly with RootCAs, NO InsecureSkipVerify!) -> BACKEND_B
	resp, negProto, err = dialTLS("custom.example.com", []string{"h2"}, &tls.Config{
		ServerName: "custom.example.com",
		RootCAs:    customPool,
		NextProtos: []string{"h2"},
	})
	if err != nil {
		t.Fatalf("strict TLS dial custom.example.com failed: %v", err)
	}
	if resp != "BACKEND_B:TROJAN_PLAINTEXT_PAYLOAD" || negProto != "h2" {
		t.Fatalf("unexpected Rule B result: resp=%q alpn=%q", resp, negProto)
	}

	// 3. Rule W (wildcard *.wild.test) -> BACKEND_WILD
	resp, _, err = dialTLS("sub.wild.test", nil, nil)
	if err != nil || resp != "BACKEND_WILD:TROJAN_PLAINTEXT_PAYLOAD" {
		t.Fatalf("wildcard dial failed: resp=%q err=%v", resp, err)
	}

	// 4. Unmatched SNI must be rejected
	if _, _, err := dialTLS("unknown.example.org", nil, nil); err == nil {
		t.Fatalf("expected unmatched SNI to fail TLS handshake")
	}

	// 5. Hot-remove Rule B while Rule A remains uninterrupted on the same physical port!
	if err := leaseB.Close(); err != nil {
		t.Fatalf("close leaseB: %v", err)
	}
	if _, _, err := dialTLS("custom.example.com", []string{"h2"}, nil); err == nil {
		t.Fatalf("expected removed SNI custom.example.com to be rejected")
	}
	resp, _, err = dialTLS("baidu.com", []string{"http/1.1"}, nil)
	if err != nil || resp != "BACKEND_A:TROJAN_PLAINTEXT_PAYLOAD" {
		t.Fatalf("expected Rule A uninterrupted after Rule B removal: resp=%q err=%v", resp, err)
	}
}

func TestTLSInbound_AcceptProxyProtocol_And_OutboundProxyProtocolV2(t *testing.T) {
	// Backend expects an outbound PROXY Protocol v2 header followed by decrypted plaintext
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen pp backend: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				br := bufio.NewReader(conn)
				hdr, err := proxyproto.Read(br)
				if err != nil {
					_, _ = conn.Write([]byte("PP_ERR:" + err.Error()))
					return
				}
				buf := make([]byte, 256)
				n, err := br.Read(buf)
				if err != nil && err != io.EOF {
					return
				}
				_, _ = conn.Write([]byte(fmt.Sprintf("%s|%s", hdr.SourceAddr.String(), string(buf[:n]))))
			}(c)
		}
	}()

	port := reserveFreeTCPPort(t)
	lm := NewListenerManager()
	eng := NewStreamEngine(StreamEngineConfig{
		RuleID:        99,
		TargetAddr:    ln.Addr().String(),
		ProxyProtocol: 2, // Send PPv2 to backend preserving real client IP
		Policy:        NewRulePolicy(0, 0, 0, nil),
	})
	t.Cleanup(func() { _ = eng.Close() })

	// Enable inbound AcceptProxyProtocol=1 on the TLS mux listener
	lease, err := lm.PrepareTLS(port, true, 1, []TLSInboundRouteSpec{
		{SNI: "pp.example.com", ALPN: []string{"http/1.1"}},
	}, eng, nil)
	if err != nil {
		t.Fatalf("PrepareTLS with acceptProxyProtocol=1 failed: %v", err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	lease.Activate()

	// Sharing the same port with mismatched acceptProxyProtocol=0 must be rejected
	if _, err := lm.PrepareTLS(port, true, 0, []TLSInboundRouteSpec{
		{SNI: "other.example.com"},
	}, eng, nil); err == nil {
		t.Fatalf("expected accept_proxy_protocol mismatch rejection on shared TLS port")
	}

	// Simulate an upstream Nginx/HAProxy sending PROXY v1 header BEFORE the TLS ClientHello
	rawConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
	if err != nil {
		t.Fatalf("dial raw tcp: %v", err)
	}
	defer rawConn.Close()
	_ = rawConn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := rawConn.Write([]byte("PROXY TCP4 203.0.113.77 10.0.0.1 54321 443\r\n")); err != nil {
		t.Fatalf("write inbound PPv1 header: %v", err)
	}

	tlsConn := tls.Client(rawConn, &tls.Config{
		ServerName:         "pp.example.com",
		InsecureSkipVerify: true,
		NextProtos:         []string{"http/1.1"},
	})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("TLS handshake after inbound PPv1 failed: %v", err)
	}
	if _, err := tlsConn.Write([]byte("PP_TLS_HELLO")); err != nil {
		t.Fatalf("write tls plaintext: %v", err)
	}
	buf := make([]byte, 256)
	n, err := tlsConn.Read(buf)
	if err != nil && err != io.EOF {
		t.Fatalf("read response: %v", err)
	}
	want := "203.0.113.77:54321|PP_TLS_HELLO"
	if got := string(buf[:n]); got != want {
		t.Fatalf("proxy-protocol + TLS offload mismatch: got %q, want %q", got, want)
	}
}
