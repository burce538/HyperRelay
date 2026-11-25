// Package diagnostics contains bounded, credential-free operational snapshots.
// Counters reset with the process or owning forwarder/pool. They are not billing.
package diagnostics

import (
	"github.com/quic-go/quic-go/nativebudget"
	"hyperrelay/pkg/resource"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v3/process"
)

var Enabled atomic.Bool

func init() { Enabled.Store(os.Getenv("HYPERRELAY_DIAGNOSTICS") == "1") }

func Peak(dst *atomic.Int64, value int64) {
	for old := dst.Load(); value > old; old = dst.Load() {
		if dst.CompareAndSwap(old, value) {
			return
		}
	}
}

type UDPStats struct {
	CachedBufferBytes    int64               `json:"cached_buffer_bytes"`
	BufferCacheAvailable bool                `json:"buffer_cache_available"`
	OwnedSessions        int64               `json:"owned_sessions"`
	SessionLimit         int                 `json:"session_limit"`
	PendingLimit         int                 `json:"pending_limit"`
	QueueDepth           int                 `json:"queue_depth"`
	BufferLimit          int64               `json:"buffer_limit_bytes"`
	BufferDenied         uint64              `json:"buffer_denied"`
	UserBuffer           *resource.WorkStats `json:"user_buffer,omitempty"`
	Partial              bool                `json:"partial,omitempty"`
	Sessions             int                 `json:"sessions"`
	Pending              int                 `json:"pending"`
	QueueOwnedPackets    int64               `json:"queue_owned_packets"`
	QueueOutsideChannel  int64               `json:"queue_outside_channel"`
	BatchWrites          uint64              `json:"batch_writes"`
	BatchPackets         uint64              `json:"batch_packets"`
	QueuedPackets        int                 `json:"queued_packets"`
	QueuedBufferBytes    int64               `json:"queued_buffer_bytes"`
	PeakBufferBytes      int64               `json:"peak_buffer_bytes"`
	PolicyDrops          uint64              `json:"policy_drops"`
	ResourceDrops        uint64              `json:"resource_drops"`
	QueueDrops           uint64              `json:"queue_drops"`
	PacketMaxWaitMS      int64               `json:"packet_max_wait_ms"`
	ExpiredDrops         uint64              `json:"expired_drops"`
	ReturnExpiredDrops   uint64              `json:"return_expired_drops"`
	ForwardWaitMaxNS     int64               `json:"forward_wait_max_ns"`
	ReturnWaitMaxNS      int64               `json:"return_wait_max_ns"`
	DialErrors           uint64              `json:"dial_errors"`
	ReadErrors           uint64              `json:"read_errors"`
	WriteErrors          uint64              `json:"write_errors"`
	ReceivedPackets      uint64              `json:"received_packets"`
	ReceivedBytes        uint64              `json:"received_bytes"`
	ForwardedPackets     uint64              `json:"forwarded_packets"`
	ForwardedBytes       uint64              `json:"forwarded_bytes"`
	ReturnPackets        uint64              `json:"return_packets"`
	ReturnBytes          uint64              `json:"return_bytes"`
	SessionsCreated      uint64              `json:"sessions_created"`
	SessionsClosed       uint64              `json:"sessions_closed"`
	ClosedIdle           uint64              `json:"closed_idle"`
	ClosedDial           uint64              `json:"closed_dial"`
	ClosedRead           uint64              `json:"closed_read"`
	ClosedWrite          uint64              `json:"closed_write"`
	ClosedShutdown       uint64              `json:"closed_shutdown"`
	QueueWaitSamples     uint64              `json:"queue_wait_samples"`
	QueueWaitNS          uint64              `json:"queue_wait_ns"`
	QueueWaitMaxNS       int64               `json:"queue_wait_max_ns"`
	Socket               SocketStats         `json:"socket"`
}

type SocketStats struct {
	Available      bool `json:"available"`
	ReadBytes      int  `json:"read_bytes"`
	WriteBytes     int  `json:"write_bytes"`
	ReadSetFailed  bool `json:"read_set_failed"`
	WriteSetFailed bool `json:"write_set_failed"`
}

type SlotStats struct {
	Slot        int    `json:"slot"`
	State       string `json:"state"`
	Connected   bool   `json:"connected"`
	SmuxVersion int    `json:"smux_version,omitempty"`
	Dials       uint64 `json:"dials"`
	DialErrors  uint64 `json:"dial_errors"`
	Opens       uint64 `json:"opens"`
	OpenErrors  uint64 `json:"open_errors"`
	Timeouts    uint64 `json:"timeouts"`
	ReadBytes   uint64 `json:"read_bytes"`
	WriteBytes  uint64 `json:"write_bytes"`
}
type PoolStats struct {
	Timings        map[string]TimingStats `json:"timings,omitempty"`
	NativeMemory   nativebudget.Stats     `json:"native_memory"`
	UDPMode        string                 `json:"udp_mode"`
	Prewarm        bool                   `json:"prewarm"`
	WarmupFinished bool                   `json:"warmup_finished"`
	ID             uint64                 `json:"id"`
	Protocol       string                 `json:"protocol"`
	QUICBackend    string                 `json:"quic_backend,omitempty"`
	References     int                    `json:"references"`
	Slots          []SlotStats            `json:"slots"`
}
type QUICStats struct {
	DatagramSizes       [4]uint64 `json:"datagram_sizes"`
	FallbackSizes       [4]uint64 `json:"fallback_sizes"`
	DatagramSent        uint64    `json:"datagram_sent"`
	DatagramReceived    uint64    `json:"datagram_received"`
	DatagramBytes       uint64    `json:"datagram_bytes"`
	FallbackSent        uint64    `json:"fallback_sent"`
	FallbackReceived    uint64    `json:"fallback_received"`
	FallbackBytes       uint64    `json:"fallback_bytes"`
	FallbackSize        uint64    `json:"fallback_size"`
	FallbackOther       uint64    `json:"fallback_other"`
	FallbackErrors      uint64    `json:"fallback_errors"`
	ChannelInitFailures uint64    `json:"channel_init_failures"`
	StreamOnlyChannels  uint64    `json:"stream_only_channels"`
	ReceiveDrops        uint64    `json:"receive_drops"`
	UnknownChannels     uint64    `json:"unknown_channels"`
	TargetWriteErrors   uint64    `json:"target_write_errors"`
	ReceiveBufferBytes  int64     `json:"receive_buffer_bytes"`
	ReceivePeakBytes    int64     `json:"receive_peak_bytes"`
}

type ProcessStats struct {
	Goroutines      int     `json:"goroutines"`
	HeapBytes       uint64  `json:"heap_bytes"`
	TotalAllocBytes uint64  `json:"total_alloc_bytes"`
	GCCount         uint32  `json:"gc_count"`
	GCPauseNS       uint64  `json:"gc_pause_ns"`
	RSSAvailable    bool    `json:"rss_available"`
	RSSBytes        uint64  `json:"rss_bytes"`
	CPUAvailable    bool    `json:"cpu_available"`
	CPUSeconds      float64 `json:"cpu_seconds"`
}

var createSelfProcess = process.NewProcess

var selfProcess struct {
	sync.Mutex
	value *process.Process
}

func Process() ProcessStats {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	s := ProcessStats{Goroutines: runtime.NumGoroutine(), HeapBytes: mem.HeapAlloc, TotalAllocBytes: mem.TotalAlloc, GCCount: mem.NumGC, GCPauseNS: mem.PauseTotalNs}
	// NewProcess checks PID existence with os.FindProcess. Repeating that check
	// creates Linux pidfds until GC; the daemon's own PID does not change.
	// Serialize the cached observation object across snapshot callers and retry
	// construction if a transient initialization error prevented caching it.
	selfProcess.Lock()
	defer selfProcess.Unlock()
	if selfProcess.value == nil {
		if p, err := createSelfProcess(int32(os.Getpid())); err == nil {
			selfProcess.value = p
		}
	}
	if p := selfProcess.value; p != nil {
		if m, e := p.MemoryInfo(); e == nil {
			s.RSSBytes, s.RSSAvailable = m.RSS, true
		}
		if c, e := p.Times(); e == nil {
			s.CPUSeconds, s.CPUAvailable = c.User+c.System, true
		}
	}
	return s
}

type TrafficStats struct {
	Storage          *TrafficStorageStats `json:"storage,omitempty"`
	PendingBytes     uint64               `json:"pending_bytes"`
	BacklogBytes     uint64               `json:"backlog_bytes"`
	PendingSequence  uint64               `json:"pending_sequence"`
	PendingAgeMS     int64                `json:"pending_age_ms"`
	AckCount         uint64               `json:"ack_count"`
	AckLastMS        int64                `json:"ack_last_ms"`
	CheckpointErrors uint64               `json:"checkpoint_errors"`
	AckPersistErrors uint64               `json:"ack_persist_errors"`
	SendAttempts     uint64               `json:"send_attempts"`
}

type TrafficStorageStats struct {
	AdmissionAllowed    bool   `json:"admission_allowed"`
	Reason              string `json:"reason"`
	AvailableBytes      uint64 `json:"available_bytes"`
	AvailableInodes     uint64 `json:"available_inodes"`
	JournalBytes        int    `json:"journal_bytes"`
	CheckedAtMS         int64  `json:"checked_at_ms"`
	LastDurableMS       int64  `json:"last_durable_ms"`
	DurabilityUncertain bool   `json:"durability_uncertain"`
	MinFreeBytes        uint64 `json:"min_free_bytes"`
	ResumeFreeBytes     uint64 `json:"resume_free_bytes"`
	JournalLimitBytes   int    `json:"journal_limit_bytes"`
}
type RuleStats struct {
	Policy         *PolicyStats `json:"policy,omitempty"`
	State          string       `json:"state,omitempty"`
	StateAgeMS     int64        `json:"state_age_ms,omitempty"`
	PoolID         uint64       `json:"pool_id,omitempty"`
	Instance       uint64       `json:"instance"`
	RuleID         uint         `json:"rule_id"`
	TCPConnections int          `json:"tcp_connections"`
	UDP            *UDPStats    `json:"udp,omitempty"`
}

// CollectionStats describes sampling, independently from business/ledger health.
// Ages use the publishing process's monotonic clock, never cross-host subtraction.
type CollectionStats struct {
	Sequence       uint64   `json:"sequence"`
	Available      bool     `json:"available"`
	AgeMS          int64    `json:"age_ms"`
	InFlight       bool     `json:"in_flight"`
	InFlightMS     int64    `json:"in_flight_ms"`
	DurationMS     int64    `json:"duration_ms"`
	DurationNS     uint64   `json:"duration_ns"`
	BudgetMS       int64    `json:"budget_ms"`
	IntervalMS     int64    `json:"interval_ms"`
	Stale          bool     `json:"stale"`
	OverBudget     bool     `json:"over_budget"`
	Missing        []string `json:"missing,omitempty"`
	RulesTruncated bool     `json:"rules_truncated"`
	PoolsTruncated bool     `json:"pools_truncated"`
}
type PolicyStats struct {
	Connections         *resource.WorkStats `json:"connections,omitempty"`
	IPs                 *IPStats            `json:"ips,omitempty"`
	UserConnections     *resource.WorkStats `json:"user_connections,omitempty"`
	UserIPs             *IPStats            `json:"user_ips,omitempty"`
	GuardDenied         uint64              `json:"guard_denied"`
	ParentDenied        uint64              `json:"parent_denied"`
	ConnectionLimit     int64               `json:"connection_limit"`
	IPLimit             int                 `json:"ip_limit"`
	SpeedLimit          int64               `json:"speed_limit_bytes_per_second"`
	UserConnectionLimit int64               `json:"user_connection_limit"`
	UserIPLimit         int                 `json:"user_ip_limit"`
	UserSpeedLimit      int64               `json:"user_speed_limit_bytes_per_second"`
}
type IPStats struct {
	Available bool   `json:"available"`
	Tracked   bool   `json:"tracked"`
	Used      int    `json:"used"`
	Limit     int    `json:"limit"`
	Denied    uint64 `json:"denied"`
}
type LifecycleStats struct {
	Available           bool `json:"available"`
	Active              int  `json:"active"`
	Preparing           int  `json:"preparing"`
	Retiring            int  `json:"retiring"`
	BuildWorkers        int  `json:"build_workers_limit"`
	CloseWorkers        int  `json:"close_workers_limit"`
	UnreclaimedLimit    int  `json:"unreclaimed_limit"`
	PoolCountsAvailable bool `json:"pool_counts_available"`
	ActivePools         int  `json:"active_pools"`
	RetiringPools       int  `json:"retiring_pools"`
}
type ControlStats struct {
	Available bool   `json:"available"`
	Received  uint64 `json:"received_version"`
	Current   uint64 `json:"current_version"`
	Pending   uint64 `json:"pending_version"`
	Queued    int    `json:"queued"`
}
type Snapshot struct {
	NativeStorageAvailable bool                          `json:"native_storage_available"`
	Resources              *resource.Snapshot            `json:"resources,omitempty"`
	Buffers                map[string]resource.WorkStats `json:"buffers,omitempty"`
	Timings                map[string]TimingStats        `json:"timings,omitempty"`
	Lifecycle              *LifecycleStats               `json:"lifecycle,omitempty"`
	Control                *ControlStats                 `json:"control,omitempty"`
	Collection             *CollectionStats              `json:"collection,omitempty"`
	NativeStorage          map[string]int64              `json:"native_storage"`
	NativeMemory           nativebudget.Stats            `json:"native_memory"`
	SecurityReclaimPending int                           `json:"security_reclaim_pending,omitempty"`
	OutboundReclaimPending int                           `json:"outbound_reclaim_pending,omitempty"`
	UDPBufferBytes         int64                         `json:"udp_buffer_bytes"`
	UDPBufferPeakBytes     int64                         `json:"udp_buffer_peak_bytes"`
	UDPSessions            int64                         `json:"udp_sessions"`
	Version                int                           `json:"version"`
	Enabled                bool                          `json:"enabled"`
	BootID                 string                        `json:"boot_id"`
	SampledAtMS            int64                         `json:"sampled_at_ms"`
	Process                ProcessStats                  `json:"process"`
	Rules                  []RuleStats                   `json:"rules"`
	RulesTotal             int                           `json:"rules_total"`
	Pools                  []PoolStats                   `json:"pools"`
	PoolsTotal             int                           `json:"pools_total"`
	QUIC                   QUICStats                     `json:"quic"`
	Traffic                TrafficStats                  `json:"traffic"`
}

func NewSnapshot(bootID string) *Snapshot {
	return &Snapshot{Version: 1, Enabled: Enabled.Load(), BootID: bootID, SampledAtMS: time.Now().UnixMilli()}
}
