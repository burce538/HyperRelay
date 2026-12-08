package agent

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hyperrelay/pkg/protocol"
)

func TestVerifyRelease_RSAAndECDSA(t *testing.T) {
	payload := []byte("hyperrelay-node-binary-payload")
	sum := sha256.Sum256(payload)

	// 1. RSA PKIX
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaPubDER, err := x509.MarshalPKIXPublicKey(&rsaPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	rsaPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rsaPubDER})
	rsaSig, err := rsa.SignPKCS1v15(rand.Reader, rsaPriv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if !verifyRelease(rsaPEM, sum[:], rsaSig) {
		t.Fatal("expected valid RSA PKIX signature to verify")
	}

	// 2. RSA PKCS#1 PUBLIC KEY fallback
	pkcs1PEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&rsaPriv.PublicKey)})
	if !verifyRelease(pkcs1PEM, sum[:], rsaSig) {
		t.Fatal("expected valid RSA PKCS1 signature to verify")
	}

	// 3. ECDSA P-256
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER})
	ecSig, err := ecdsa.SignASN1(rand.Reader, ecPriv, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if !verifyRelease(ecPEM, sum[:], ecSig) {
		t.Fatal("expected valid ECDSA signature to verify")
	}

	// 4. Tampered digest, invalid PEM, oversized signature
	tampered := sum
	tampered[0] ^= 0xff
	if verifyRelease(rsaPEM, tampered[:], rsaSig) {
		t.Fatal("expected tampered digest to fail")
	}
	if verifyRelease([]byte("not-pem"), sum[:], rsaSig) {
		t.Fatal("expected bad PEM to fail")
	}
	if verifyRelease(ecPEM, sum[:], make([]byte, (16<<10)+1)) {
		t.Fatal("expected oversized signature to fail")
	}
}

func TestInstallNodeRelease_SecurityGuardsAndFetch(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "release-signing.pub")
	rsaPriv, _ := rsa.GenerateKey(rand.Reader, 2048)
	pubDER, _ := x509.MarshalPKIXPublicKey(&rsaPriv.PublicKey)
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "node")
	if err := os.WriteFile(exe, []byte("cur"), 0o755); err != nil {
		t.Fatal(err)
	}
	digestHex := hex.EncodeToString(make([]byte, sha256.Size))

	if err := installNodeRelease(context.Background(), "https://x.invalid", keyPath, exe, "invalid-arch", digestHex); err == nil {
		t.Fatal("expected invalid arch error")
	}
	if err := installNodeRelease(context.Background(), "http://127.0.0.1:8080", keyPath, exe, "amd64", digestHex); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected non-HTTPS rejection, got %v", err)
	}
	if err := installNodeRelease(context.Background(), "https://x.invalid", filepath.Join(dir, "missing.pub"), exe, "amd64", digestHex); err == nil {
		t.Fatal("expected missing key error")
	}

	// Verify fetchRelease blocks HTTP redirects & oversized files
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/target", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("123456789"))
	}))
	defer srv.Close()

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if _, err := fetchRelease(context.Background(), client, srv.URL+"/redirect", 1024); err == nil {
		t.Fatal("expected redirect to be rejected")
	}
	if _, err := fetchRelease(context.Background(), client, srv.URL+"/big", 4); err == nil {
		t.Fatal("expected oversized response to be rejected")
	}
}

func TestHandleTerminal_DisabledDuplicateAndClose(t *testing.T) {
	var sent []protocol.TerminalFrame
	send := func(f protocol.TerminalFrame) error {
		sent = append(sent, f)
		return nil
	}
	id := strings.Repeat("a", 48)

	// Invalid ID length should be ignored silently
	out := handleTerminal(context.Background(), nil, true, protocol.TerminalFrame{ID: "short", Kind: "open"}, send)
	if out != nil || len(sent) != 0 {
		t.Fatalf("expected short ID ignored, got out=%v sent=%v", out, sent)
	}

	// Disabled terminal replies with error frame
	out = handleTerminal(context.Background(), nil, false, protocol.TerminalFrame{ID: id, Kind: "open"}, send)
	if out != nil || len(sent) != 1 || sent[0].Kind != "error" {
		t.Fatalf("expected disabled terminal error frame, got out=%v sent=%v", out, sent)
	}

	// Existing active session blocks concurrent open
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	active := &nodeTerminal{id: id, input: make(chan []byte, 1), ctx: ctx, cancel: cancel}
	id2 := strings.Repeat("b", 48)
	sent = nil
	out = handleTerminal(context.Background(), active, true, protocol.TerminalFrame{ID: id2, Kind: "open"}, send)
	if out != active || len(sent) != 1 || sent[0].Kind != "error" {
		t.Fatalf("expected concurrent session rejection, got out=%v sent=%v", out, sent)
	}

	// Close frame cancels matching session
	_ = handleTerminal(context.Background(), active, true, protocol.TerminalFrame{ID: id, Kind: "close"}, send)
	if active.ctx.Err() == nil {
		t.Fatal("expected active terminal session to be cancelled on close")
	}
}
