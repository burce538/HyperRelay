# Nyanpass L08 patch

Base: quic-go v0.64.1, with its upstream license retained. Production Go/assembly
sources are copied without upstream example, integration-test or test-fixture
directories. `NYANPASS_UPSTREAM.json` records each copied upstream file hash.

Changes are limited to `connection.go` and `datagram_queue.go`: add
`Conn.SendDatagramContext` and cancellable send-queue admission. Existing
`SendDatagram` retains its background-context behavior. Cancellation removes a
waiting submission, without closing a shared QUIC connection or retracting an
already admitted Datagram. Datagram wire format, queue bounds, congestion
control, PMTU, and delivery semantics are unchanged.

This resolves the L08 cancellation boundary; it is not an acceptance of the
deferred hot-MTU recovery scenario. Targeted queue tests live beside the patch;
real QUIC blackhole/cancellation/shared-channel tests live in `pkg/tunnel`.


## RF05 (2026-11-03)

The L08 scope above is historical. RF05a2 sends CONNECTION_CLOSE on dial
cancellation after remote admission instead of silently destroying the local
connection. Fully lost close notifications still require peer protocol timeout.

RF05d adds the shared nativebudget subpackage used by both local forks, Config
and Transport budget parents, captured packet/frame/sent-history ownership,
stream reassembly metadata high-water accounting, pre-copy datagram admission,
and bounded closed-CID ownership. Packet drops, send errors, accept queues,
shutdown, lost/acked history, and crypto streams explicitly retire their storage.
Project factories reserve fixed QUIC metadata before construction; raw third-party
library users do not automatically receive that project admission reservation.

Use the root module replacements; do not edit the global module cache. Upstream
hash records remain pristine-source provenance, not hashes of patched files.
Regressions and the memory / RSS distinction are documented in
../../docs/refactor/RF05/NATIVE_MEMORY_RESULTS.md. Reconcile these hooks and
owned-storage lifetimes when updating upstream; do not retain only window sizes.
