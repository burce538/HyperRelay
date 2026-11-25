package tunnel

import (
	"context"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"
)

// RustQUIC owns the private local transport worker for one Go agent.
// Scope, policy, target dialing and accounting are still enforced by this agent.
type RustQUIC struct {
	dir, socket string
	cmd         *exec.Cmd
	lifetime    io.WriteCloser
	done        chan struct{}
	closeOnce   sync.Once
}

func StartRustQUIC(binaryPath string) (*RustQUIC, error) {
	if runtime.GOOS != "linux" {
		return nil, fmt.Errorf("Rust QUIC backend requires Linux")
	}
	binaryPath, err := filepath.Abs(binaryPath)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "nyanpass-qr-")
	if err != nil {
		return nil, err
	}
	worker := &RustQUIC{dir: dir, socket: filepath.Join(dir, "quic.sock"), done: make(chan struct{})}
	worker.cmd = exec.Command(binaryPath, "agent-bridge", worker.socket)
	worker.cmd.Stderr = os.Stderr
	worker.lifetime, err = worker.cmd.StdinPipe()
	if err == nil {
		err = worker.cmd.Start()
	}
	if err != nil {
		if worker.lifetime != nil {
			_ = worker.lifetime.Close()
		}
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("start Rust QUIC worker: %w", err)
	}
	go func() {
		_ = worker.cmd.Wait()
		close(worker.done)
	}()
	deadline := time.NewTimer(EstablishmentTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-worker.done:
			worker.Close()
			return nil, fmt.Errorf("Rust QUIC worker exited before ready")
		case <-deadline.C:
			worker.Close()
			return nil, fmt.Errorf("Rust QUIC worker readiness timed out")
		case <-tick.C:
			if socket, err := os.Stat(worker.socket); err == nil && socket.Mode()&os.ModeSocket != 0 {
				return worker, nil
			}
		}
	}
}

func (w *RustQUIC) Close() {
	w.closeOnce.Do(func() {
		_ = w.lifetime.Close()
		select {
		case <-w.done:
		case <-time.After(3 * time.Second):
			_ = w.cmd.Process.Kill()
			<-w.done
		}
		_ = os.RemoveAll(w.dir)
	})
}

func (w *RustQUIC) Done() <-chan struct{} { return w.done }

type rustRequest struct {
	Op       string `json:"op"`
	ID       uint64 `json:"id,omitempty"`
	Addr     string `json:"addr,omitempty"`
	Peer     string `json:"peer,omitempty"`
	Cert     []byte `json:"cert,omitempty"`
	Key      []byte `json:"key,omitempty"`
	Capacity int    `json:"capacity,omitempty"`
}

type rustReply struct {
	Code      uint8  `json:"code"`
	ID        uint64 `json:"id"`
	Local     string `json:"local"`
	Remote    string `json:"remote"`
	Datagrams bool   `json:"datagrams"`
}

func readRustReply(socket io.Reader) (rustReply, error) {
	var response rustReply
	var length [4]byte
	if _, err := io.ReadFull(socket, length[:]); err != nil {
		return response, err
	}
	n := binary.BigEndian.Uint32(length[:])
	if n > 16*1024 {
		return response, fmt.Errorf("invalid Rust QUIC reply length")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(socket, data); err != nil {
		return response, err
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return response, err
	}
	if response.Code != 0 {
		return response, fmt.Errorf("Rust QUIC worker rejected operation")
	}
	return response, nil
}

// withRustDeadline also observes cancellation for contexts without a deadline.
func withRustDeadline(ctx context.Context, conn net.Conn, operation func() error) error {
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
		close(done)
	})
	err := operation()
	if !stop() {
		<-done
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return conn.SetDeadline(time.Time{})
}

func (w *RustQUIC) call(ctx context.Context, request rustRequest) (*net.UnixConn, rustReply, error) {
	var response rustReply
	data, err := json.Marshal(request)
	if err != nil {
		return nil, response, err
	}
	socket, err := (&net.Dialer{}).DialContext(ctx, "unix", w.socket)
	if err != nil {
		return nil, response, err
	}
	err = withRustDeadline(ctx, socket, func() error {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(data)))
		request := net.Buffers{size[:], data}
		if _, err := request.WriteTo(socket); err != nil {
			return err
		}
		response, err = readRustReply(socket)
		return err
	})
	if err != nil {
		_ = socket.Close()
		return nil, response, fmt.Errorf("Rust QUIC %s: %w", request.Op, err)
	}
	return socket.(*net.UnixConn), response, nil
}

func (w *RustQUIC) listen(ctx context.Context, addr string, identity *Identity, capacity int) (*net.UnixConn, net.Addr, error) {
	tls, err := identity.TLSConfig()
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.MarshalPKCS8PrivateKey(tls.Certificates[0].PrivateKey)
	if err != nil {
		return nil, nil, err
	}
	socket, info, err := w.call(ctx, rustRequest{
		Op: "listen", Addr: addr, Cert: tls.Certificates[0].Certificate[0], Key: key, Capacity: capacity,
	})
	return socket, rustQUICAddr(info.Local), err
}

func (w *RustQUIC) dial(ctx context.Context, addr string, _ int) (Session, error) {
	security, _ := ctx.Value(securityContextKey{}).(*ClientSecurity)
	if security == nil {
		return nil, ErrTunnelAuthorization
	}
	socket, info, err := w.call(ctx, rustRequest{Op: "dial", Addr: addr, Peer: security.Peer})
	if err != nil {
		return nil, err
	}
	return newQUICSession(w.connection(socket, info)), nil
}

type rustQUICAddr string

func (a rustQUICAddr) String() string  { return string(a) }
func (a rustQUICAddr) Network() string { return "udp" }

type rustQUICConn struct {
	worker *RustQUIC
	watch  *net.UnixConn
	info   rustReply
	ctx    context.Context
	cancel context.CancelFunc
	txGate chan struct{}
	tx     *net.UnixConn
	rx     *net.UnixConn // one receiver per physical QUIC connection
}

func (w *RustQUIC) connection(watch *net.UnixConn, info rustReply) *rustQUICConn {
	ctx, cancel := context.WithCancel(context.Background())
	conn := &rustQUICConn{worker: w, watch: watch, info: info, ctx: ctx, cancel: cancel, txGate: make(chan struct{}, 1)}
	go func() {
		var byte [1]byte
		_, _ = watch.Read(byte[:])
		cancel()
		_ = watch.Close()
	}()
	return conn
}

func (c *rustQUICConn) Context() context.Context { return c.ctx }
func (c *rustQUICConn) LocalAddr() net.Addr      { return rustQUICAddr(c.info.Local) }
func (c *rustQUICConn) RemoteAddr() net.Addr     { return rustQUICAddr(c.info.Remote) }
func (c *rustQUICConn) SupportsDatagrams() bool  { return c.info.Datagrams }
func (c *rustQUICConn) CloseWithError(_ quic.ApplicationErrorCode, _ string) error {
	c.cancel()
	return c.watch.Close()
}

func (c *rustQUICConn) Open(ctx context.Context) (quicWireStream, error) {
	return c.stream(ctx, "open")
}
func (c *rustQUICConn) Accept(ctx context.Context) (quicWireStream, error) {
	return c.stream(ctx, "accept")
}
func (c *rustQUICConn) stream(ctx context.Context, op string) (quicWireStream, error) {
	socket, response, err := c.worker.call(ctx, rustRequest{Op: op, ID: c.info.ID})
	if err != nil {
		return nil, err
	}
	if c.ctx.Err() != nil {
		_ = socket.Close()
		return nil, net.ErrClosed
	}
	ctx, cancel := context.WithCancel(c.ctx)
	return &rustQUICStream{UnixConn: socket, conn: c, id: response.ID, ctx: ctx, cancel: cancel}, nil
}

func (c *rustQUICConn) datagramSocket(ctx context.Context, op string) (*net.UnixConn, error) {
	socket, _, err := c.worker.call(ctx, rustRequest{Op: op, ID: c.info.ID})
	if err != nil {
		return nil, err
	}
	context.AfterFunc(c.ctx, func() { _ = socket.Close() })
	return socket, nil
}

func (c *rustQUICConn) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	if c.rx == nil {
		socket, err := c.datagramSocket(ctx, "receive_datagrams")
		if err != nil {
			return nil, err
		}
		c.rx = socket
	}
	var size [2]byte
	if _, err := io.ReadFull(c.rx, size[:]); err != nil {
		return nil, err
	}
	data := make([]byte, int(binary.BigEndian.Uint16(size[:])))
	_, err := io.ReadFull(c.rx, data)
	return data, err
}

func (c *rustQUICConn) SendDatagramPartsContext(ctx context.Context, prefix, payload []byte) error {
	n := len(prefix) + len(payload)
	if n > 65535 {
		return &quic.DatagramTooLargeError{}
	}
	select {
	case c.txGate <- struct{}{}:
		defer func() { <-c.txGate }()
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return io.ErrClosedPipe
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.ctx.Err() != nil {
		return io.ErrClosedPipe
	}
	if c.tx == nil {
		socket, err := c.datagramSocket(ctx, "send_datagrams")
		if err != nil {
			return err
		}
		c.tx = socket
	}
	var ack [1]byte
	err := withRustDeadline(ctx, c.tx, func() error {
		var size [2]byte
		binary.BigEndian.PutUint16(size[:], uint16(n))
		buffers := net.Buffers{size[:], prefix, payload}
		if _, err := buffers.WriteTo(c.tx); err != nil {
			return err
		}
		_, err := io.ReadFull(c.tx, ack[:])
		return err
	})
	if err != nil {
		// Admission is ambiguous after an IPC failure. Retire the physical
		// connection so callers cannot retry or fall back on the same session.
		_ = c.CloseWithError(0, "datagram IPC interrupted")
		return io.ErrClosedPipe
	}
	if ack[0] != 0 {
		return &quic.DatagramTooLargeError{}
	}
	return nil
}

type rustQUICStream struct {
	*net.UnixConn
	conn      *rustQUICConn
	id        uint64
	ctx       context.Context
	cancel    context.CancelFunc
	fin       atomic.Bool
	closeOnce sync.Once
}

func (s *rustQUICStream) Context() context.Context { return s.ctx }
func (s *rustQUICStream) LocalAddr() net.Addr      { return s.conn.LocalAddr() }
func (s *rustQUICStream) RemoteAddr() net.Addr     { return s.conn.RemoteAddr() }
func (s *rustQUICStream) CloseWrite() error {
	if err := s.UnixConn.CloseWrite(); err != nil {
		return err
	}
	s.fin.Store(true)
	return nil
}
func (s *rustQUICStream) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		_ = s.UnixConn.Close()
		if !s.fin.Load() && s.conn.ctx.Err() == nil {
			ctx, cancel := context.WithTimeout(s.conn.ctx, 100*time.Millisecond)
			defer cancel()
			if socket, _, err := s.conn.worker.call(ctx, rustRequest{Op: "reset", ID: s.id}); err == nil {
				_ = socket.Close()
			}
		}
	})
	return nil
}
