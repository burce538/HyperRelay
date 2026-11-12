package quic

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/quic-go/quic-go/nativebudget"
)

func TestRF05NativeQUICBlockedReadPressureAndExit(t *testing.T) {
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	serverBudget := nativebudget.New(nil, 256<<10)
	clientBudget := nativebudget.New(nil, 2<<20)
	socket, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer socket.Close()
	tr := &Transport{Conn: socket, NativeMemoryBudget: serverBudget}
	defer tr.Close()
	listener, e := tr.Listen(&tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"rf05-native"}}, &Config{NativeMemoryBudget: serverBudget, InitialStreamReceiveWindow: 1 << 20, MaxStreamReceiveWindow: 1 << 20, InitialConnectionReceiveWindow: 1 << 20, MaxConnectionReceiveWindow: 1 << 20})
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, e := DialAddr(ctx, socket.LocalAddr().String(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"rf05-native"}}, &Config{NativeMemoryBudget: clientBudget})
	if e != nil {
		t.Fatal(e)
	}
	defer client.CloseWithError(0, "")
	server, e := listener.Accept(ctx)
	if e != nil {
		t.Fatal(e)
	}
	stream, e := client.OpenStreamSync(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = stream.Write([]byte{1}); e != nil {
		t.Fatal(e)
	}
	writes := make(chan error, 1)
	if _, e = server.AcceptStream(ctx); e != nil {
		t.Fatal(e)
	} // deliberately never read it
	go func() { _, e := stream.Write(make([]byte, 4<<20)); writes <- e }()
	select {
	case e = <-writes:
		if e == nil {
			t.Fatal("blocked receiver accepted all input")
		}
	case <-ctx.Done():
		t.Fatal("native pressure failed to terminate bounded write")
	}
	client.CloseWithError(0, "")
	server.CloseWithError(0, "")
	listener.Close()
	tr.Close()
	end := time.Now().Add(time.Second)
	for (serverBudget.Stats().Used != 0 || clientBudget.Stats().Used != 0) && time.Now().Before(end) {
		time.Sleep(time.Millisecond)
	}
	if serverBudget.Stats().Used != 0 || clientBudget.Stats().Used != 0 || serverBudget.Stats().Rejected == 0 {
		t.Fatal("native pressure owners retained", serverBudget.Stats(), clientBudget.Stats())
	}
	t.Logf("RF05_NATIVE_QUIC_PRESSURE server=%+v client=%+v", serverBudget.Stats(), clientBudget.Stats())
}
