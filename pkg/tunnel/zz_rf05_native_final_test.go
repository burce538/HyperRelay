package tunnel

import "testing"

func TestZZRF05NativePackageAllOwnersReleased(t *testing.T) {
	waitRF05NativeZero(t)
	t.Logf("RF05_NATIVE_FINAL %+v classes=%+v", NativeMemoryDiagnostics(), NativeStorageDiagnostics())
}
