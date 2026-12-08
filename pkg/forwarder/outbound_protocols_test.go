package forwarder

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math/big"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/daeuniverse/outbound/ciphers"
	"github.com/daeuniverse/outbound/common"
	"github.com/daeuniverse/outbound/netproxy"
	"github.com/daeuniverse/outbound/protocol"
	ssproto "github.com/daeuniverse/outbound/protocol/shadowsocks"
	"github.com/daeuniverse/outbound/protocol/trojanc"
	tuicproto "github.com/daeuniverse/outbound/protocol/tuic"
	"github.com/daeuniverse/quic-go"
	"github.com/google/uuid"
)

func selfSignedTLSConfig(nextProtos []string) *tls.Config {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		panic(err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
		NextProtos:   nextProtos,
		MinVersion:   tls.VersionTLS13,
	}
}

func readSocks5Addr(r io.Reader) (string, uint16, error) {
	var head [1]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", 0, err
	}
	var host string
	switch head[0] {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(ip[:]).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return "", 0, err
		}
		buf := make([]byte, l[0])
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		host = string(buf)
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(ip[:]).String()
	}
	var portBuf [2]byte
	if _, err := io.ReadFull(r, portBuf[:]); err != nil {
		return "", 0, err
	}
	return host, binary.BigEndian.Uint16(portBuf[:]), nil
}

func TestOutboundProtocols_SOCKS5_TCPAndUDP(t *testing.T) {
	udpRelay, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpRelay.Close()
	udpPort := udpRelay.LocalAddr().(*net.UDPAddr).Port

	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := udpRelay.ReadFrom(buf)
			if err != nil {
				return
			}
			// RFC 1928 UDP packet: RSV(2) + FRAG(1) + ATYP + ADDR + PORT + PAYLOAD
			if n < 10 {
				continue
			}
			r := bytes.NewReader(buf[3:n])
			dstHost, dstPort, err := readSocks5Addr(r)
			if err != nil {
				continue
			}
			payload := buf[n-r.Len() : n]
			reply := make([]byte, 0, n+16)
			reply = append(reply, 0, 0, 0, 1)
			reply = append(reply, net.ParseIP("127.0.0.1").To4()...)
			reply = binary.BigEndian.AppendUint16(reply, dstPort)
			reply = append(reply, []byte("s5udp:"+dstHost+":")...)
			reply = append(reply, payload...)
			_, _ = udpRelay.WriteTo(reply, from)
		}
	}()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var greet [2]byte
				if _, err := io.ReadFull(c, greet[:]); err != nil {
					return
				}
				methods := make([]byte, greet[1])
				if _, err := io.ReadFull(c, methods); err != nil {
					return
				}
				// Require user/pass auth (0x02)
				_, _ = c.Write([]byte{0x05, 0x02})
				var authHead [2]byte
				if _, err := io.ReadFull(c, authHead[:]); err != nil {
					return
				}
				u := make([]byte, authHead[1])
				if _, err := io.ReadFull(c, u); err != nil {
					return
				}
				var pLen [1]byte
				if _, err := io.ReadFull(c, pLen[:]); err != nil {
					return
				}
				p := make([]byte, pLen[0])
				if _, err := io.ReadFull(c, p); err != nil {
					return
				}
				if string(u) != "s5user" || string(p) != "s5pass" {
					_, _ = c.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = c.Write([]byte{0x01, 0x00})

				var req [3]byte
				if _, err := io.ReadFull(c, req[:]); err != nil {
					return
				}
				host, port, err := readSocks5Addr(c)
				if err != nil {
					return
				}
				switch req[1] {
				case 0x01: // CONNECT
					resp := []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0}
					_, _ = c.Write(resp)
					_, _ = io.WriteString(c, "s5tcp:"+host+":"+string(rune('0'+port%10))+":")
					_, _ = io.Copy(c, c)
				case 0x03: // UDP ASSOCIATE
					resp := []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1}
					resp = binary.BigEndian.AppendUint16(resp, uint16(udpPort))
					_, _ = c.Write(resp)
					_, _ = io.Copy(io.Discard, c)
				}
			}(conn)
		}
	}()

	for _, pair := range [][2]string{{"socks5", "socks5://"}, {"socks", "socks://"}} {
		kind, prefix := pair[0], pair[1]
		dialer, err := NewOutboundDialer(kind, prefix+"s5user:s5pass@"+ln.Addr().String())
		if err != nil {
			t.Fatalf("%s NewOutboundDialer: %v", kind, err)
		}
		defer dialer.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		tcpConn, err := dialer.Dial(ctx, "tcp", "example.test:443")
		if err != nil {
			t.Fatalf("%s TCP dial: %v", kind, err)
		}
		if _, err := tcpConn.Write([]byte("ping")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64)
		_ = tcpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := tcpConn.Read(buf)
		if err != nil {
			t.Fatalf("%s TCP read: %v", kind, err)
		}
		got := string(buf[:n])
		if !bytes.Contains([]byte(got), []byte("s5tcp:example.test")) {
			t.Fatalf("%s unexpected TCP reply: %q", kind, got)
		}
		_ = tcpConn.Close()

		udpConn, err := dialer.Dial(ctx, "udp", "127.0.0.1:9001")
		if err != nil {
			t.Fatalf("%s UDP dial: %v", kind, err)
		}
		if _, err := udpConn.Write([]byte("uping")); err != nil {
			t.Fatal(err)
		}
		_ = udpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		un, err := udpConn.Read(buf)
		if err != nil {
			t.Fatalf("%s UDP read: %v", kind, err)
		}
		if string(buf[:un]) != "s5udp:127.0.0.1:uping" {
			t.Fatalf("%s unexpected UDP reply: %q", kind, buf[:un])
		}
		_ = udpConn.Close()
	}
}

func TestOutboundProtocols_Shadowsocks_TCPAndUDP(t *testing.T) {
	cipherName := "aes-256-gcm"
	password := "ss-test-secret-key"
	conf := ciphers.AeadCiphersConf[cipherName]
	masterKey := common.EVPBytesToKey(password, conf.KeyLen)

	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpLn.Close()
	_, portStr, _ := net.SplitHostPort(tcpLn.Addr().String())

	// Also listen on the same port for UDP (daeuniverse SS uses single port for TCP & UDP)
	udpLn, err := net.ListenPacket("udp", tcpLn.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer udpLn.Close()

	go func() {
		for {
			raw, err := tcpLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				fake := &netproxy.FakeNetConn{Conn: c}
				ssConn, err := ssproto.NewTCPConn(fake, protocol.Metadata{Cipher: cipherName, IsClient: false}, masterKey, nil)
				if err != nil {
					return
				}
				buf := make([]byte, 512)
				n, err := ssConn.Read(buf)
				if err != nil {
					return
				}
				sz, err := ssproto.BytesSizeForMetadata(buf[:n])
				if err != nil {
					return
				}
				payload := append([]byte{}, buf[sz:n]...)
				if len(payload) == 0 {
					n, err = ssConn.Read(buf)
					if err != nil {
						return
					}
					payload = append(payload, buf[:n]...)
				}
				_, _ = ssConn.Write(append([]byte("sstcp:"), payload...))
				_, _ = io.Copy(ssConn, ssConn)
			}(raw)
		}
	}()

	go func() {
		encBuf := make([]byte, 4096)
		plainBuf := make([]byte, 4096)
		for {
			n, from, err := udpLn.ReadFrom(encBuf)
			if err != nil {
				return
			}
			pn, err := ssproto.DecryptUDP(plainBuf, &ssproto.Key{CipherConf: conf, MasterKey: masterKey}, encBuf[:n], ciphers.ShadowsocksReusedInfo)
			if err != nil {
				continue
			}
			sz, err := ssproto.BytesSizeForMetadata(plainBuf[:pn])
			if err != nil {
				continue
			}
			replyMeta := ssproto.Metadata{Metadata: protocol.Metadata{Type: protocol.MetadataTypeIPv4, Hostname: "127.0.0.1", Port: 9002}}
			prefix, err := replyMeta.BytesFromPool()
			if err != nil {
				continue
			}
			chunk := append(append([]byte{}, prefix...), append([]byte("ssudp:"), plainBuf[sz:pn]...)...)
			salt := make([]byte, conf.SaltLen)
			_, _ = rand.Read(salt)
			outPkt, err := ssproto.EncryptUDPFromPool(&ssproto.Key{CipherConf: conf, MasterKey: masterKey}, chunk, salt, ciphers.ShadowsocksReusedInfo)
			if err != nil {
				continue
			}
			_, _ = udpLn.WriteTo(outPkt, from)
		}
	}()

	userInfo := base64.RawURLEncoding.EncodeToString([]byte(cipherName + ":" + password))
	for _, pair := range [][2]string{{"shadowsocks", "ss://"}, {"ss", "shadowsocks://"}} {
		kind, scheme := pair[0], pair[1]
		dialer, err := NewOutboundDialer(kind, scheme+userInfo+"@127.0.0.1:"+portStr)
		if err != nil {
			t.Fatalf("%s NewOutboundDialer: %v", kind, err)
		}
		defer dialer.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		tcpConn, err := dialer.Dial(ctx, "tcp", "example.test:443")
		if err != nil {
			t.Fatalf("%s TCP dial: %v", kind, err)
		}
		_, _ = tcpConn.Write([]byte("hello"))
		buf := make([]byte, 64)
		_ = tcpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := tcpConn.Read(buf)
		if err != nil || string(buf[:n]) != "sstcp:hello" {
			t.Fatalf("%s TCP echo mismatch: got=%q err=%v", kind, buf[:n], err)
		}
		_ = tcpConn.Close()

		udpConn, err := dialer.Dial(ctx, "udp", "127.0.0.1:9002")
		if err != nil {
			t.Fatalf("%s UDP dial: %v", kind, err)
		}
		_, _ = udpConn.Write([]byte("uhello"))
		_ = udpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err = udpConn.Read(buf)
		if err != nil || string(buf[:n]) != "ssudp:uhello" {
			t.Fatalf("%s UDP echo mismatch: got=%q err=%v", kind, buf[:n], err)
		}
		_ = udpConn.Close()
	}
}

func TestOutboundProtocols_Trojan_TCPAndUDP(t *testing.T) {
	password := "trojan-test-secret"
	hash := sha256.New224()
	hash.Write([]byte(password))
	expectedHex := hex.EncodeToString(hash.Sum(nil))

	ln, err := tls.Listen("tcp", "127.0.0.1:0", selfSignedTLSConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				passLine, err := br.ReadString('\n')
				if err != nil || len(passLine) < 58 || passLine[:56] != expectedHex {
					return
				}
				cmdByte, err := br.ReadByte()
				if err != nil {
					return
				}
				netName := trojanc.ParseNetwork(cmdByte)
				var meta trojanc.Metadata
				if _, err := meta.Unpack(br); err != nil {
					return
				}
				// Consume trailing CRLF after Trojan request header
				var crlf [2]byte
				_, _ = io.ReadFull(br, crlf[:])

				if netName == "tcp" {
					buf := make([]byte, 256)
					n, err := br.Read(buf)
					if err != nil {
						return
					}
					_, _ = c.Write(append([]byte("trtcp:"+meta.Hostname+":"), buf[:n]...))
					return
				}
				// UDP over Trojan PacketConn framing: ATYP+DST+PORT+LEN(2)+CRLF+PAYLOAD
				for {
					var pmeta trojanc.Metadata
					if _, err := pmeta.Unpack(br); err != nil {
						return
					}
					var lenBuf [2]byte
					if _, err := io.ReadFull(br, lenBuf[:]); err != nil {
						return
					}
					plen := binary.BigEndian.Uint16(lenBuf[:])
					var skip [2]byte
					_, _ = io.ReadFull(br, skip[:])
					payload := make([]byte, plen)
					if _, err := io.ReadFull(br, payload); err != nil {
						return
					}
					replyPayload := append([]byte("trudp:"), payload...)
					respMeta := trojanc.Metadata{
						Metadata: protocol.Metadata{Type: protocol.MetadataTypeIPv4, Hostname: pmeta.Hostname, Port: pmeta.Port},
						Network:  "udp",
					}
					pkt := make([]byte, respMeta.Len()+4+len(replyPayload))
					trojanc.SealUDP(respMeta, pkt, replyPayload)
					_, _ = c.Write(pkt)
				}
			}(raw)
		}
	}()

	for _, pair := range [][2]string{{"trojan", "trojan://"}, {"trojan-go", "trojan-go://"}} {
		kind, scheme := pair[0], pair[1]
		dialer, err := NewOutboundDialer(kind, scheme+password+"@"+ln.Addr().String()+"?allowInsecure=1")
		if err != nil {
			t.Fatalf("%s NewOutboundDialer: %v", kind, err)
		}
		defer dialer.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		tcpConn, err := dialer.Dial(ctx, "tcp", "example.test:443")
		if err != nil {
			t.Fatalf("%s TCP dial: %v", kind, err)
		}
		_, _ = tcpConn.Write([]byte("ping"))
		buf := make([]byte, 128)
		_ = tcpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := tcpConn.Read(buf)
		if err != nil || string(buf[:n]) != "trtcp:example.test:ping" {
			t.Fatalf("%s TCP mismatch: got=%q err=%v", kind, buf[:n], err)
		}
		_ = tcpConn.Close()

		udpConn, err := dialer.Dial(ctx, "udp", "127.0.0.1:9003")
		if err != nil {
			t.Fatalf("%s UDP dial: %v", kind, err)
		}
		_, _ = udpConn.Write([]byte("uping"))
		_ = udpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err = udpConn.Read(buf)
		if err != nil || string(buf[:n]) != "trudp:uping" {
			t.Fatalf("%s UDP mismatch: got=%q err=%v", kind, buf[:n], err)
		}
		_ = udpConn.Close()
	}
}

func TestOutboundProtocols_TUIC_TCPAndUDP(t *testing.T) {
	userUUID := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	password := "tuic-test-secret"

	ql, err := quic.ListenAddr("127.0.0.1:0", selfSignedTLSConfig([]string{"h3"}), &quic.Config{
		EnableDatagrams: true,
		MaxIdleTimeout:  30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ql.Close()

	go func() {
		for {
			qconn, err := ql.Accept(context.Background())
			if err != nil {
				return
			}
			go func(qc quic.Connection) {
				defer qc.CloseWithError(0, "done")
				go func() {
					for {
						uni, err := qc.AcceptUniStream(context.Background())
						if err != nil {
							return
						}
						if _, err := tuicproto.ReadAuthenticate(bufio.NewReader(uni)); err != nil {
							t.Logf("tuic ReadAuthenticate err: %v", err)
						}
					}
				}()

				// Handle bi-directional Connect TCP streams
				go func() {
					for {
						st, err := qc.AcceptStream(context.Background())
						if err != nil {
							return
						}
						go func(s quic.Stream) {
							defer s.Close()
							br := bufio.NewReader(s)
							connCmd, err := tuicproto.ReadConnect(br)
							if err != nil {
								return
							}
							buf := make([]byte, 256)
							n, err := br.Read(buf)
							if err != nil {
								return
							}
							_, _ = s.Write(append([]byte("tuictcp:"+connCmd.ADDR.String()+":"), buf[:n]...))
							_, _ = io.Copy(s, s)
						}(st)
					}
				}()

				// Handle native datagram Packet UDP frames
				for {
					msg, err := qc.ReceiveDatagram(context.Background())
					if err != nil {
						return
					}
					pkt, err := tuicproto.ReadPacket(bytes.NewReader(msg))
					if err != nil {
						continue
					}
					respData := append([]byte("tuicudp:"), pkt.DATA...)
					respPkt := tuicproto.NewPacket(pkt.ASSOC_ID, pkt.PKT_ID, 1, 0, uint16(len(respData)), pkt.ADDR, respData, tuicproto.Ver5)
					var out bytes.Buffer
					if err := respPkt.WriteTo(&out); err != nil {
						continue
					}
					_ = qc.SendDatagram(out.Bytes())
				}
			}(qconn)
		}
	}()

	link := "tuic://" + userUUID.String() + ":" + password + "@" + ql.Addr().String() + "?alpn=h3&congestion_control=bbr&allowInsecure=1"
	dialer, err := NewOutboundDialer("tuic", link)
	if err != nil {
		t.Fatalf("tuic NewOutboundDialer: %v", err)
	}
	defer dialer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tcpConn, err := dialer.Dial(ctx, "tcp", "127.0.0.1:443")
	if err != nil {
		t.Fatalf("tuic TCP dial: %v", err)
	}
	_, _ = tcpConn.Write([]byte("tping"))
	buf := make([]byte, 128)
	_ = tcpConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, err := tcpConn.Read(buf)
	if err != nil || string(buf[:n]) != "tuictcp:127.0.0.1:443:tping" {
		t.Fatalf("tuic TCP mismatch: got=%q err=%v", buf[:n], err)
	}
	_ = tcpConn.Close()

	udpConn, err := dialer.Dial(ctx, "udp", netip.MustParseAddrPort("127.0.0.1:9004").String())
	if err != nil {
		t.Fatalf("tuic UDP dial: %v", err)
	}
	_, _ = udpConn.Write([]byte("uping"))
	_ = udpConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, err = udpConn.Read(buf)
	if err != nil || string(buf[:n]) != "tuicudp:uping" {
		t.Fatalf("tuic UDP mismatch: got=%q err=%v", buf[:n], err)
	}
	_ = udpConn.Close()
}

func TestLoadBalancer_RandomLeastLoadRoundAndIPHash(t *testing.T) {
	targets := []string{"198.51.100.1:80", "198.51.100.2:80", "198.51.100.3:80"}
	peerA := &net.TCPAddr{IP: net.ParseIP("203.0.113.10"), Port: 40000}

	// 1. random hits multiple distinct targets over 40 draws
	lbRand := NewLoadBalancer("random", targets)
	seen := make(map[string]bool)
	for i := 0; i < 40; i++ {
		tgt, idx := lbRand.SelectTarget(peerA)
		if idx < 0 || idx >= len(targets) {
			t.Fatalf("invalid random index %d", idx)
		}
		seen[tgt] = true
	}
	if len(seen) < 2 {
		t.Fatalf("expected random policy to spread selections across >=2 targets, saw %v", seen)
	}

	// 2. least_load picks the target with minimum active connections
	lbLeast := NewLoadBalancer("least_load", targets)
	lbLeast.activeConns[0] = 5
	lbLeast.activeConns[1] = 2
	lbLeast.activeConns[2] = 0
	if tgt, idx := lbLeast.SelectTarget(peerA); idx != 2 || tgt != targets[2] {
		t.Fatalf("expected least_load idx=2 (%s), got idx=%d (%s)", targets[2], idx, tgt)
	}
	lbLeast.activeConns[2] = 4
	if tgt, idx := lbLeast.SelectTarget(peerA); idx != 1 || tgt != targets[1] {
		t.Fatalf("expected least_load idx=1 (%s), got idx=%d (%s)", targets[1], idx, tgt)
	}

	// 3. round rotates sequentially & ip_hash is deterministic per client IP
	lbRound := NewLoadBalancer("round", targets)
	for i := 0; i < 6; i++ {
		if _, idx := lbRound.SelectTarget(peerA); idx != i%len(targets) {
			t.Fatalf("round step %d got idx=%d", i, idx)
		}
	}
	lbHash := NewLoadBalancer("ip_hash", targets)
	firstTgt, firstIdx := lbHash.SelectTarget(peerA)
	for i := 0; i < 5; i++ {
		if tgt, idx := lbHash.SelectTarget(peerA); tgt != firstTgt || idx != firstIdx {
			t.Fatalf("ip_hash drifted for same IP: got %s/%d want %s/%d", tgt, idx, firstTgt, firstIdx)
		}
	}
}
