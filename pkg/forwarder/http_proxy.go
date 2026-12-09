package forwarder

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"hyperrelay/pkg/relay"
)

type bufferedProxyConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedProxyConn) Read(b []byte) (int, error) { return c.reader.Read(b) }
func (c *bufferedProxyConn) CloseWrite() error          { return relay.CloseWrite(c.Conn) }

// Establish CONNECT before returning a tunnel ACK. The delegated HTTP dialer
// performs a lazy first-Write handshake, outside the caller's dial lifetime.
func dialHTTPProxy(ctx context.Context, dialBase func(context.Context, string, string) (net.Conn, error), proxy *url.URL, target string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	port := proxy.Port()
	if port == "" {
		port = "80"
		if proxy.Scheme == "https" {
			port = "443"
		}
	}
	if dialBase == nil {
		var d net.Dialer
		dialBase = d.DialContext
	}
	raw, err := dialBase(ctx, "tcp", net.JoinHostPort(proxy.Hostname(), port))
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { raw.Close(); close(done) })
	var conn net.Conn = raw
	if deadline, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(deadline)
	}
	if proxy.Scheme == "https" {
		secured := tls.Client(raw, &tls.Config{ServerName: proxy.Hostname(), MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
		err = secured.HandshakeContext(ctx)
		conn = secured
	}
	var reader *bufio.Reader
	if err == nil {
		request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
		if proxy.User != nil {
			password, _ := proxy.User.Password()
			request.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(proxy.User.Username()+":"+password)))
		}
		err = request.Write(conn)
		if err == nil {
			reader = bufio.NewReader(conn)
			var response *http.Response
			response, err = http.ReadResponse(reader, request)
			if err == nil && (response.StatusCode < 200 || response.StatusCode >= 300) {
				err = fmt.Errorf("proxy rejected CONNECT (status %d)", response.StatusCode)
			}
			// Successful CONNECT has no HTTP content: subsequent bytes are the
			// tunnel, including bytes already buffered by ReadResponse.
		}
	}
	if !stop() {
		<-done
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		raw.Close()
		return nil, err
	}
	if err = raw.SetDeadline(time.Time{}); err != nil {
		raw.Close()
		return nil, err
	}
	return &bufferedProxyConn{Conn: conn, reader: reader}, nil
}
