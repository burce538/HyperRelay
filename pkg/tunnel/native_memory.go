package tunnel

import (
	"context"
	"github.com/quic-go/quic-go/nativebudget"
	"hyperrelay/pkg/diagnostics"
)

// Conservative per-QUIC-connection metadata admission reserve. This is NOT
// allocated RSS: it covers bounded ACK/history, control queues, crypto scratch,
// and fixed stream/accept state. Payload buffers retain separate actual claims.
const quicMetadataReserve int64 = 1 << 20

// Detail collection is selected once at process startup; runtime sampling
// toggles do not reinterpret already live claims.
func init()                        { nativebudget.ConfigureClassTracking(diagnostics.Enabled.Load()) }
func NativeStorageAvailable() bool { return nativebudget.ClassTrackingEnabled() }

func nativeQUICAdmission(parent *nativebudget.Budget) (*nativebudget.Budget, *nativebudget.Claim, error) {
	b := nativebudget.New(nativebudget.Parent(parent), nativebudget.ConnectionLimit)
	claim := new(nativebudget.Claim)
	if !claim.AcquireReserve(b, quicMetadataReserve) {
		return nil, nil, nativebudget.ErrCapacity
	}
	claim.SetKind(nativebudget.ReservedState)
	b.EnableCache()
	return b, claim, nil
}
func nativePoolContext(ctx context.Context, b *nativebudget.Budget) context.Context {
	return nativebudget.WithContext(ctx, b)
}
func NativeMemoryDiagnostics() nativebudget.Stats { return nativebudget.Process.Stats() }

func NativeStorageDiagnostics() map[string]int64 { return nativebudget.ClassBreakdown() }
