# Local smux patch

RF05a1 (2026-11-03): `waitRead` distinguishes a graceful peer FIN from a bare
local abort when the terminal `die` signal also wakes the reader. Two-sided
FIN cleanup closes both signals; randomly selecting `die` must not report
`io.ErrClosedPipe` after a complete response. With peer FIN observed, both wake
sources use the same buffered-data/EOF decision: retry only while data remains,
otherwise return EOF directly for Read and WriteTo. Without FIN, keep the abort error.
Socket/protocol/deadline errors are not converted to EOF. The controlled
`fin_cleanup_wakeup_test.go` fails on the prior production source and covers
smux v1/v2 plus buffered delivery and unchanged error cases. No wire-format,
flow-control, allocator, or dependency-version change is included.

Source: `github.com/xtaci/smux v1.5.57`, copied from the Go module cache.

Original module checksum: `h1:N72VbGoSYxgcm6mPOYX0QzEZNVD3UI/JlVvAtXF+WrY=`.
The MIT license and all original Go source/test files are retained.

L04 patch: `stream.tryHalfCloseCleanup` must not recycle unread receive buffers
when both peers have sent FIN. Keep such a stream until its owner drains and
closes it. This does not change the wire format or protocol version. Empty
streams retain the upstream automatic cleanup behavior.

`halfclose_buffer_test.go` reproduces truncation for protocol versions 1 and 2
by delaying the client read until the server has written its response and FIN.
Upstream's tests are kept for regression verification on the existing lab VM.

The root `go.mod` uses a local replacement so builds are reproducible. When
upgrading upstream, verify this regression and remove the replacement only
after the upstream behavior is confirmed fixed. Do not edit the global cache.

L06 patch: add `OpenStreamContext` and `CloseContext`, preserving the existing
background-context APIs. Context cancellation interrupts control-frame queueing
and completion waits without closing unrelated streams. The result channel is
not returned to its pool while a pending send may still use it. `context_test.go`
covers a blocked SYN. A SYN already queued on a blocked physical writer can
reach the peer later; server addressing/ACK deadlines reclaim such idle streams.

L07 patch: expose `IsUnusable` for terminal socket/protocol failures, and add
`CloseWriteContext` so rule cancellation can interrupt a pending FIN. Pool
adapters retire an unusable transport immediately. TLS physical retirement
closes the raw socket before TLS close_notify; managed streams cancel their
FIN wait and bound forced close to 100 ms. Normal EOF retains ordered FIN.

L07 write cancellation: add WriteContext for v1/v2 streams. Cancellable data
frames obtain an owned allocator buffer; sendLoop returns it only after the
physical write completes. Session close excludes new queue producers, stops
queue workers, and drains remaining owned frames. This avoids reuse of caller
buffers while canceled frames are still queued. Legacy Write uses its original
background-context behavior. Managed tunnel streams use WriteContext, adding
one pooled copy per data frame; performance must be remeasured in P01/P03.
write_context_test.go blocks one stream, cancels a queued second stream, mutates
the caller buffer, and verifies original bytes reach the peer without closing
the healthy shared session (v1/v2). Transport failure channels let the pool
retire sockets immediately rather than wait for keepalive.

The application also keys shared pools by the outbound process BootID. A
control reconnect keeps that ID; an actual process restart changes it and must
not reuse old QUIC connection IDs. Master retains prior routes while waiting
for outbound handshakes during its startup grace period and exposes pending
configuration until the corresponding generation is dispatched/acknowledged.


RF05d (2026-11-03): bounded native session / stream state, rounded allocator
capacity, ring high-water storage, and queued cancellation copies use captured
budgets. Close joins the receive worker as well as send/shaper work and drains
unaccepted streams. Read / abort / EOF cleanup retires actual owners. The added
quic-go/nativebudget dependency refers to the shared package in the root local
replacement; it does not route smux data through the QUIC engine. Use the root
module to build and test these coordinated forks. Exact scope, conservative
metadata allowances and Linux evidence are in
../../docs/refactor/RF05/NATIVE_MEMORY_RESULTS.md.

TC follow-up (2026-11-05): `PrimeContext` sends a standard empty NOP through
the existing control queue. The HTTP plaintext dialer uses it once during
physical establishment so the server's first-byte probe does not race the
first periodic keepalive. No frame encoding, keepalive interval, stream
authorization or traffic accounting changes. The establishing caller closes
the whole unpublished session if the initial write fails or is canceled.
