package tunnel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
)

var securityMagic = []byte{0xee, 0x53, 0x02}

type authorizedRequest struct {
	mode       byte
	scope      uint
	channel    uint32
	port       int
	host, peer string
}

func signedMessage(domain string, parts ...[]byte) []byte {
	message := []byte(domain)
	for _, part := range parts {
		message = append(message, part...)
	}
	return message
}
func writeFull(writer io.Writer, data []byte) error {
	n, e := writer.Write(data)
	if e == nil && n != len(data) {
		e = io.ErrShortWrite
	}
	return e
}

func clientAuthorize(ctx context.Context, conn net.Conn, security *ClientSecurity, mode byte, channel uint32, host string, port int) error {
	if security == nil || security.Identity == nil || scopeFor(ctx, security) == 0 {
		return ErrTunnelAuthorization
	}
	peer, e := ParsePublicKey(security.Peer)
	if e != nil {
		return e
	}
	nonce := make([]byte, 32)
	if _, e = rand.Read(nonce); e != nil {
		return e
	}
	initial := append(append([]byte(nil), securityMagic...), nonce...)
	if e = writeFull(conn, initial); e != nil {
		return e
	}
	reply := make([]byte, 32+ed25519.SignatureSize)
	if _, e = io.ReadFull(conn, reply); e != nil {
		return e
	}
	if !ed25519.Verify(peer, signedMessage("hyperrelay-server-v2", nonce, reply[:32]), reply[32:]) {
		return ErrTunnelAuthorization
	}
	body := make([]byte, 16+len(host)+32)
	body[0] = mode
	binary.BigEndian.PutUint64(body[1:9], uint64(scopeFor(ctx, security)))
	binary.BigEndian.PutUint32(body[9:13], channel)
	binary.BigEndian.PutUint16(body[13:15], uint16(port))
	body[15] = byte(len(host))
	copy(body[16:], host)
	copy(body[16+len(host):], security.Identity.public)
	signature := ed25519.Sign(security.Identity.private, signedMessage("hyperrelay-client-v2", peer, nonce, reply[:32], body))
	return writeFull(conn, append(body, signature...))
}

func serverAuthorize(conn io.ReadWriter, security *ServerSecurity) (authorizedRequest, error) {
	var request authorizedRequest
	if security == nil || security.Identity == nil {
		return request, ErrTunnelAuthorization
	}
	initial := make([]byte, 35)
	if _, e := io.ReadFull(conn, initial[:3]); e != nil {
		return request, e
	}
	if !bytes.Equal(initial[:3], securityMagic) {
		return request, ErrTunnelAuthorization
	}
	if _, e := io.ReadFull(conn, initial[3:]); e != nil {
		return request, e
	}
	nonce := make([]byte, 32)
	if _, e := rand.Read(nonce); e != nil {
		return request, e
	}
	signature := ed25519.Sign(security.Identity.private, signedMessage("hyperrelay-server-v2", initial[3:], nonce))
	if e := writeFull(conn, append(append([]byte(nil), nonce...), signature...)); e != nil {
		return request, e
	}
	header := make([]byte, 16)
	if _, e := io.ReadFull(conn, header); e != nil {
		return request, e
	}
	length := int(header[15])
	if length == 0 || header[0] > 2 {
		return request, ErrTunnelAuthorization
	}
	tail := make([]byte, length+32+64)
	if _, e := io.ReadFull(conn, tail); e != nil {
		return request, e
	}
	body := append(append([]byte(nil), header...), tail[:length+32]...)
	peer := ed25519.PublicKey(tail[length : length+32])
	if !ed25519.Verify(peer, signedMessage("hyperrelay-client-v2", security.Identity.public, initial[3:], nonce, body), tail[length+32:]) {
		return request, ErrTunnelAuthorization
	}
	scope := binary.BigEndian.Uint64(header[1:9])
	if scope == 0 || uint64(uint(scope)) != scope {
		return request, ErrTunnelAuthorization
	}
	request = authorizedRequest{mode: header[0], scope: uint(scope), channel: binary.BigEndian.Uint32(header[9:13]), port: int(binary.BigEndian.Uint16(header[13:15])), host: string(tail[:length]), peer: base64.RawStdEncoding.EncodeToString(peer)}
	if validateTarget(request.host, request.port) != nil {
		return request, ErrTunnelAuthorization
	}
	return request, nil
}
