package forwarder

import (
	"context"
	"sync"
	"time"
)

const udpSessionShardCount = 32

type udpSessionShard struct {
	mu       sync.RWMutex
	sessions map[clientKey]*UDPSession
}

// One table belongs to exactly one PacketEngine lifetime and immutable return
// path. Its identity is the rule-generation/listener namespace: tables are never
// shared or reopened, including compatible physical listener handoffs.
type udpSessionTable struct {
	shards [udpSessionShardCount]udpSessionShard
}

func (t *udpSessionTable) shard(key clientKey) *udpSessionShard {
	h := uint32(2166136261)
	for _, b := range key.ip {
		h = (h ^ uint32(b)) * 16777619
	}
	h = (h ^ uint32(key.port>>8)) * 16777619
	h = (h ^ uint32(byte(key.port))) * 16777619
	for i := 0; i < len(key.zone); i++ {
		h = (h ^ uint32(key.zone[i])) * 16777619
	}
	return &t.shards[h&(udpSessionShardCount-1)]
}

func (t *udpSessionTable) lookup(key clientKey) *UDPSession {
	s := t.shard(key)
	s.mu.RLock()
	conn := s.sessions[key]
	s.mu.RUnlock()
	return conn
}

func (t *udpSessionTable) remove(key clientKey, session *UDPSession) {
	s := t.shard(key)
	s.mu.Lock()
	if s.sessions[key] == session {
		delete(s.sessions, key)
	}
	s.mu.Unlock()
}

// Detach under each short shard lock; the caller closes sessions outside locks.
// A drained table stays empty because PacketEngine stops admission first.
func (t *udpSessionTable) detach(now time.Time, idle time.Duration, all bool) []*UDPSession {
	var detached []*UDPSession
	for i := range t.shards {
		s := &t.shards[i]
		s.mu.Lock()
		for key, session := range s.sessions {
			if all || packetStamp(now)-session.lastActive.Load() > int64(idle) {
				delete(s.sessions, key)
				detached = append(detached, session)
			}
		}
		if all {
			s.sessions = nil
		}
		s.mu.Unlock()
	}
	return detached
}

// Diagnostic snapshots may span concurrent mutations, as did queue lengths in
// the previous implementation. No global index lock enters the packet hot path.
func (t *udpSessionTable) stats() (sessions, queued int) {
	for i := range t.shards {
		s := &t.shards[i]
		s.mu.RLock()
		sessions += len(s.sessions)
		for _, session := range s.sessions {
			queued += len(session.sendQueue)
		}
		s.mu.RUnlock()
	}
	return
}

func (t *udpSessionTable) tryStats(ctx context.Context) (sessions, queued int, complete bool) {
	complete = true
	for i := range t.shards {
		if ctx.Err() != nil {
			return sessions, queued, false
		}
		s := &t.shards[i]
		if !s.mu.TryRLock() {
			complete = false
			continue
		}
		sessions += len(s.sessions)
		for _, session := range s.sessions {
			if ctx.Err() != nil {
				complete = false
				break
			}
			queued += len(session.sendQueue)
		}
		s.mu.RUnlock()
	}
	return
}

// Includes producer reservations, channel items, local prefetch and actual I/O.
// Queue ownership is conservatively held through submission completion.
func (t *udpSessionTable) queueOwnership(ctx context.Context) (owned, outside int64, complete bool) {
	complete = true
	for i := range t.shards {
		if ctx.Err() != nil {
			return owned, outside, false
		}
		s := &t.shards[i]
		if !s.mu.TryRLock() {
			complete = false
			continue
		}
		for _, session := range s.sessions {
			n := session.queueSlots.Used()
			owned += n
			if extra := n - int64(len(session.sendQueue)); extra > 0 {
				outside += extra
			}
		}
		s.mu.RUnlock()
	}
	return
}
