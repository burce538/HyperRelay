package relay

import (
	"net"
	"sync"
)

// BorrowIO is only for a known worker (or joined worker group). The caller must
// stop every use of the returned view before release. Close still belongs to
// the original owner and may race I/O; release does not close the connection.
// Unknown connections retain their ordinary per-operation protection.
func BorrowIO(conn net.Conn) (net.Conn, func(), error) {
	if owner, ok := conn.(interface {
		BorrowIO() (net.Conn, func(), error)
	}); ok {
		return owner.BorrowIO()
	}
	if udp, ok := conn.(*net.UDPConn); ok {
		view := &nativePacketConn{UDPConn: udp}
		return view, view.releaseReader, nil
	}
	return conn, func() {}, nil
}

// WorkerIO retains the original Close owner while bypassing only a pinned
// owner's per-operation references. Check still rejects revoked/closed work.
// It intentionally exposes no ReaderFrom/WriterTo that could bypass wrappers.
type WorkerIO struct {
	net.Conn
	Owner net.Conn
	Check func() error
}

func (c *WorkerIO) StreamWriteSize() int { return StreamWriteSize(c.Conn) }

func (c *WorkerIO) Read(b []byte) (int, error) {
	if c.Check != nil {
		if err := c.Check(); err != nil {
			return 0, err
		}
	}
	return c.Conn.Read(b)
}
func (c *WorkerIO) Write(b []byte) (int, error) {
	if c.Check != nil {
		if err := c.Check(); err != nil {
			return 0, err
		}
	}
	return c.Conn.Write(b)
}
func (c *WorkerIO) CloseWrite() error {
	if c.Check != nil {
		if err := c.Check(); err != nil {
			return err
		}
	}
	return CloseWrite(c.Conn)
}
func (c *WorkerIO) Close() error { return c.Owner.Close() }

// ReleaseIO is a cold, idempotent unwind of inner then outer lifetime pins.
func ReleaseIO(inner, outer func()) func() {
	var once sync.Once
	return func() { once.Do(func() { inner(); outer() }) }
}
