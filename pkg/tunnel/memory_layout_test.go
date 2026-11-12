package tunnel

import (
	"encoding/json"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/resource"
	"testing"
	"unsafe"
)

func TestRF03MemoryLayoutTunnel(t *testing.T) {
	cfg := defaultSmuxConfig()
	data := map[string]any{"smux_version": cfg.Version, "smux_receive_tokens": cfg.MaxReceiveBuffer, "smux_stream_setting": cfg.MaxStreamBuffer, "smux_frame_setting": cfg.MaxFrameSize, "quic_application_receive_budget": datagramReceiveBudget.Limit(), "pool_struct": unsafe.Sizeof(MultiSessionPool{}), "slot_counters": unsafe.Sizeof(slotCounters{}), "slot_mutex": unsafe.Sizeof(contextMutex{}), "slot_interface": unsafe.Sizeof((*Session)(nil)), "session_interface": unsafe.Sizeof([1]Session{}), "quic_datagram_channel": unsafe.Sizeof(QuicDatagramConn{}), "security_struct": unsafe.Sizeof(ServerSecurity{}), "authorized_conn_struct": unsafe.Sizeof(authorizedConn{}), "inbound_budget": unsafe.Sizeof(resource.InboundBudget{}), "work_budget": unsafe.Sizeof(resource.WorkBudget{}), "byte_budget": unsafe.Sizeof(pool.ByteBudget{}), "outbound_default": resource.DefaultOutboundSlots, "endpoint_default": resource.DefaultPeerOutboundSlots}
	raw, _ := json.Marshal(data)
	t.Log("RF03_TUNNEL_LAYOUT " + string(raw))
}
