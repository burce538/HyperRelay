//go:build linux && (amd64 || arm64)

package relay

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestLinuxMultiMessageABI(t *testing.T) {
	if !NativePacketBatchSupported() {
		t.Fatal("expected native recvmmsg/sendmmsg batching on linux amd64/arm64")
	}
	hdrSize := unsafe.Sizeof(unix.Msghdr{})
	if got := unsafe.Offsetof(multiMessage{}.length); got != hdrSize {
		t.Fatalf("multiMessage.length offset = %d, want %d", got, hdrSize)
	}
	if got := unsafe.Sizeof(multiMessage{}); got != hdrSize+8 {
		t.Fatalf("multiMessage size = %d, want %d", got, hdrSize+8)
	}
}
