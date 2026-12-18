//go:build linux && (amd64 || arm64)

package relay

import (
	"encoding/binary"
	"errors"
	"golang.org/x/sys/unix"
	"net"
	"hyperrelay/pkg/pool"
	"runtime"
	"unsafe"
)

// Linux 64-bit (amd64/arm64) mmsghdr ABI. Other targets retain the ordinary net path.
type multiMessage struct {
	header unix.Msghdr
	length uint32
	_      uint32
}

func nativeBatchMode() PacketBatchMode { return PacketNative }
func (r *UDPBatchReader) Read() ([]Datagram, error) {
	r.Release()
	raw, e := r.conn.SyscallConn()
	if e != nil {
		return nil, e
	}
	var headers [PacketBatchSize]multiMessage
	var vectors [PacketBatchSize]unix.Iovec
	var names [PacketBatchSize]unix.RawSockaddrAny
	var count int
	var opErr error
	e = raw.Read(func(fd uintptr) bool {
		// Read callbacks can repeat after EAGAIN. No extra buffer survives that wait.
		count = 1
		r.messages[0].Data = *r.base
		// Charge additional batch bookkeeping as well as each pooled slot. The
		// fixed baseline slot/worker stack retains its original accounting scope.
		metadata := int64(unsafe.Sizeof(headers) + unsafe.Sizeof(vectors) + unsafe.Sizeof(names) + unsafe.Sizeof(r.messages) + unsafe.Sizeof(r.addresses) + unsafe.Sizeof(r.ips) + unsafe.Sizeof(r.extra))
		budget := pool.UDPProcessBudget
		if budget.TryAcquire(metadata) {
			r.batchBudget = budget
			r.batchMetadata = metadata
			for i := range r.extra {
				p, ok := pool.BorrowPacket(pool.BufferSize, pool.UDPProcessBudget)
				if !ok {
					break
				}
				r.extra[i] = p
				r.messages[count].Data = p.Bytes()
				count++
			}
			if count == 1 {
				r.Release()
			}
		}
		captureDestination := r.destination != nil && r.destination.Load()
		if captureDestination && r.controls == nil {
			// Keep fixed ancillary storage only on readers that need it.
			r.controls = new([PacketBatchSize][128]byte)
		}
		for i := 0; i < count; i++ {
			headers[i] = multiMessage{}
			vectors[i] = unix.Iovec{Base: &r.messages[i].Data[0], Len: uint64(len(r.messages[i].Data))}
			headers[i].header.Iov = &vectors[i]
			headers[i].header.Iovlen = 1
			headers[i].header.Name = (*byte)(unsafe.Pointer(&names[i]))
			headers[i].header.Namelen = uint32(unsafe.Sizeof(names[i]))
			if captureDestination {
				headers[i].header.Control = &r.controls[i][0]
				headers[i].header.Controllen = uint64(len(r.controls[i]))
			}
		}
		for {
			n, _, errno := unix.Syscall6(unix.SYS_RECVMMSG, fd, uintptr(unsafe.Pointer(&headers[0])), uintptr(count), unix.MSG_DONTWAIT, 0, 0)
			if errno == unix.EINTR {
				continue
			}
			if errno == unix.EAGAIN {
				r.Release()
				return false
			}
			if errno != 0 {
				r.Release()
				opErr = errno
				return true
			}
			count = int(n)
			return true
		}
	})
	runtime.KeepAlive(r)
	if e != nil {
		r.Release()
		return nil, e
	}
	if opErr != nil {
		return nil, opErr
	}
	// A short ready batch must not pin fifteen unused payload slots while a
	// downstream writer blocks. Only buffers that actually received data survive.
	for i := max(count-1, 0); i < len(r.extra); i++ {
		r.extra[i].Release()
		r.extra[i] = pool.Packet{}
	}
	used := 0
	for i := 0; i < count; i++ {
		if headers[i].header.Flags&unix.MSG_TRUNC != 0 {
			continue
		}
		a := &r.addresses[i]
		*a = net.UDPAddr{}
		switch names[i].Addr.Family {
		case unix.AF_INET:
			sa := (*unix.RawSockaddrInet4)(unsafe.Pointer(&names[i]))
			copy(r.ips[i][:4], sa.Addr[:])
			a.IP = net.IP(r.ips[i][:4])
			a.Port = int(binary.BigEndian.Uint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:]))
		case unix.AF_INET6:
			sa := (*unix.RawSockaddrInet6)(unsafe.Pointer(&names[i]))
			copy(r.ips[i][:], sa.Addr[:])
			a.IP = net.IP(r.ips[i][:])
			a.Port = int(binary.BigEndian.Uint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:]))
			if sa.Scope_id != 0 {
				if iface, err := net.InterfaceByIndex(int(sa.Scope_id)); err == nil {
					a.Zone = iface.Name
				}
			}
		default:
			continue
		}
		message := Datagram{Data: r.messages[i].Data[:int(headers[i].length)], Addr: a}
		if n := headers[i].header.Controllen; n != 0 {
			message.Local = udpDestination(r.controls[i][:n])
		}
		r.messages[used] = message
		used++
	}
	return r.messages[:used], nil
}

// WriteUDPBatch submits one bounded batch. RawConn.Write handles EAGAIN through
// netpoll. A successful prefix is returned immediately; the caller owns retries.
func WriteUDPBatch(c *net.UDPConn, p [][]byte, a *net.UDPAddr) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(p) > PacketBatchSize {
		return 0, errors.New("UDP batch too large")
	}
	raw, e := c.SyscallConn()
	if e != nil {
		return 0, e
	}
	var headers [PacketBatchSize]multiMessage
	var vectors [PacketBatchSize]unix.Iovec
	var name unix.RawSockaddrAny
	var nameLen uint32
	if a != nil {
		if a.Port < 0 || a.Port > 65535 {
			return 0, errors.New("invalid UDP destination port")
		}
		// A dual-stack socket needs mapped IPv4 addresses in an IPv6 sockaddr.
		ipv6 := c.LocalAddr().(*net.UDPAddr).IP.To4() == nil
		if !ipv6 {
			ip := a.IP.To4()
			if ip == nil {
				return 0, errors.New("IPv6 destination on IPv4 socket")
			}
			sa := (*unix.RawSockaddrInet4)(unsafe.Pointer(&name))
			sa.Family = unix.AF_INET
			copy(sa.Addr[:], ip)
			binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:], uint16(a.Port))
			nameLen = unix.SizeofSockaddrInet4
		} else {
			sa := (*unix.RawSockaddrInet6)(unsafe.Pointer(&name))
			sa.Family = unix.AF_INET6
			ip := a.IP.To16()
			if ip == nil {
				return 0, errors.New("invalid UDP destination")
			}
			copy(sa.Addr[:], ip)
			binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:], uint16(a.Port))
			if a.Zone != "" {
				iface, err := net.InterfaceByName(a.Zone)
				if err != nil {
					return 0, err
				}
				sa.Scope_id = uint32(iface.Index)
			}
			nameLen = unix.SizeofSockaddrInet6
		}
	}
	for i, b := range p {
		if len(b) > 65535 {
			return 0, errors.New("UDP packet too large")
		}
		if len(b) > 0 {
			vectors[i].Base = &b[0]
		}
		vectors[i].Len = uint64(len(b))
		headers[i].header.Iov = &vectors[i]
		headers[i].header.Iovlen = 1
		if a != nil {
			headers[i].header.Name = (*byte)(unsafe.Pointer(&name))
			headers[i].header.Namelen = nameLen
		}
	}
	n := 0
	var opErr error
	e = raw.Write(func(fd uintptr) bool {
		for {
			done, _, errno := unix.Syscall6(unix.SYS_SENDMMSG, fd, uintptr(unsafe.Pointer(&headers[0])), uintptr(len(p)), unix.MSG_DONTWAIT, 0, 0)
			if errno == unix.EINTR {
				continue
			}
			if errno == unix.EAGAIN {
				return false
			}
			if errno != 0 {
				opErr = errno
			} else {
				n = int(done)
			}
			return true
		}
	})
	runtime.KeepAlive(p)
	if e != nil {
		return n, e
	}
	return n, opErr
}
