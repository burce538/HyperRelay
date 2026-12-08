package agent

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type trafficJournalState struct {
	Stream   string                      `json:"stream"`
	Sequence uint64                      `json:"sequence"`
	Pending  *protocol.RuleReportPayload `json:"pending,omitempty"`
	Backlog  map[uint]uint64             `json:"backlog"`
}
type trafficJournal struct {
	health              atomic.Pointer[trafficStorageHealth]
	spaceProbe          func(string) (trafficSpace, error)
	syncDirectory       func(string) error
	lastDurable         time.Time
	journalBytes        int
	writeFailed         bool
	durabilityUncertain bool
	diskProtected       bool
	ownerBlocked        bool
	observed            trafficObservations
	pendingSince        time.Time
	mu                  sync.Mutex
	path                string
	state               trafficJournalState
	release             func() error
	closed              bool
}
type journalCommitError struct{ error }

func openTrafficJournal(directory string) (*trafficJournal, error) {
	if e := os.MkdirAll(directory, 0700); e != nil {
		return nil, e
	}
	release, e := lockTrafficJournal(filepath.Join(directory, "traffic.lock"))
	if e != nil {
		return nil, e
	}
	opened := false
	defer func() {
		if !opened {
			release()
		}
	}()
	j := &trafficJournal{path: filepath.Join(directory, "traffic.json"), release: release}
	f, e := os.Open(j.path)
	var data []byte
	if e == nil {
		data, e = io.ReadAll(io.LimitReader(f, trafficJournalLimit+1))
		closeErr := f.Close()
		if e == nil {
			e = closeErr
		}
	}
	if os.IsNotExist(e) {
		nonce := make([]byte, 16)
		if _, e = rand.Read(nonce); e != nil {
			return nil, e
		}
		j.state = trafficJournalState{Stream: hex.EncodeToString(nonce), Backlog: make(map[uint]uint64)}
		if e = j.persist(); e != nil {
			return nil, e
		}
		opened = true
		return j, nil
	}
	if e != nil {
		return nil, e
	}
	if len(data) > trafficJournalLimit {
		return nil, errors.New("traffic journal exceeds size limit")
	}
	if isMigrationFence(data) {
		return nil, errors.New("traffic state fenced for migration; resume explicit traffic-migrate")
	}
	if e = json.Unmarshal(data, &j.state); e != nil {
		return nil, e
	}
	if e = validateTrafficState(&j.state); e != nil {
		return nil, e
	}
	if e = j.persist(); e != nil {
		return nil, e
	}
	opened = true
	if j.state.Pending != nil {
		j.pendingSince = time.Now()
	}
	return j, nil
}
func (j *trafficJournal) persist() error {
	err := j.persistState()
	if err == nil {
		j.lastDurable = time.Now()
		j.writeFailed = false
		j.durabilityUncertain = false
	} else {
		j.writeFailed = true
		var committed journalCommitError
		j.durabilityUncertain = errors.As(err, &committed)
	}
	j.refreshStorage(j.journalBytes, err)
	return err
}
func (j *trafficJournal) persistState() error {
	if len(j.state.Backlog) > trafficBacklogLimit {
		return errors.New("traffic backlog exceeds key limit")
	}
	data, e := json.Marshal(j.state)
	if e != nil {
		return e
	}
	j.journalBytes = len(data)
	if len(data) > trafficJournalLimit {
		return errors.New("traffic journal exceeds size limit")
	}
	f, e := os.CreateTemp(filepath.Dir(j.path), ".traffic-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	closed := f.Close()
	if e == nil {
		e = closed
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, j.path); e != nil {
		return e
	}
	if runtime.GOOS != "windows" {
		if j.syncDirectory != nil {
			if e := j.syncDirectory(filepath.Dir(j.path)); e != nil {
				return journalCommitError{e}
			}
			return nil
		}
		dir, e := os.Open(filepath.Dir(j.path))
		if e != nil {
			return journalCommitError{e}
		}
		defer dir.Close()
		if e = dir.Sync(); e != nil {
			return journalCommitError{e}
		}
	}
	return nil
}
func (j *trafficJournal) checkpoint(reports []protocol.TrafficStatItem) error {
	span := j.observed.checkpointTime.Begin()
	defer span.End()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return net.ErrClosed
	}
	oldBytes, _ := json.Marshal(j.state)
	oldSince := j.pendingSince
	rollback := func(e error) error {
		var restored trafficJournalState
		_ = json.Unmarshal(oldBytes, &restored)
		j.state = restored
		j.pendingSince = oldSince
		j.writeFailed = true
		j.journalBytes = len(oldBytes)
		j.refreshStorage(j.journalBytes, e)
		return e
	}
	for _, r := range reports {
		if r.Bytes == 0 {
			continue
		}
		if r.RuleID == 0 {
			return rollback(errors.New("invalid traffic rule identity"))
		}
		if _, exists := j.state.Backlog[r.RuleID]; !exists && len(j.state.Backlog) >= trafficBacklogLimit {
			return rollback(errors.New("traffic backlog exceeds key limit"))
		}
		if r.Bytes > math.MaxInt64-j.state.Backlog[r.RuleID] {
			return rollback(errors.New("traffic backlog overflow"))
		}
		j.state.Backlog[r.RuleID] += r.Bytes
	}
	if j.state.Pending == nil && len(j.state.Backlog) > 0 {
		if j.state.Sequence >= math.MaxInt64 {
			return rollback(errors.New("traffic sequence exhausted"))
		}
		ids := make([]uint, 0, len(j.state.Backlog))
		for id := range j.state.Backlog {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, k int) bool { return ids[i] < ids[k] })
		var total uint64
		batch := &protocol.RuleReportPayload{Stream: j.state.Stream, Sequence: j.state.Sequence + 1}
		for _, id := range ids {
			if len(batch.Stats) >= 4096 {
				break
			}
			n := j.state.Backlog[id]
			if n > math.MaxInt64-total {
				break
			}
			if n > 0 {
				total += n
				batch.Stats = append(batch.Stats, protocol.TrafficStatItem{RuleID: id, Bytes: n})
			}
			delete(j.state.Backlog, id)
		}
		j.state.Sequence++
		j.state.Pending = batch
		j.pendingSince = time.Now()
	}
	if len(reports) == 0 && string(oldBytes) == string(mustJSON(j.state)) && !j.writeFailed && time.Since(j.lastDurable) < 30*time.Second {
		j.refreshStorage(j.journalBytes, nil)
		return nil
	}
	if e := j.persist(); e != nil {
		var committed journalCommitError
		if errors.As(e, &committed) {
			return e
		}
		return rollback(e)
	}
	return nil
}
func mustJSON(value interface{}) []byte { data, _ := json.Marshal(value); return data }
func (j *trafficJournal) pending() *protocol.RuleReportPayload {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.state.Pending == nil {
		return nil
	}
	copy := *j.state.Pending
	copy.Stats = append([]protocol.TrafficStatItem(nil), copy.Stats...)
	return &copy
}
func (j *trafficJournal) stream() string { j.mu.Lock(); defer j.mu.Unlock(); return j.state.Stream }
func (j *trafficJournal) acknowledge(ack protocol.TrafficAckPayload) error {
	span := j.observed.ackTime.Begin()
	defer span.End()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return net.ErrClosed
	}
	if ack.Receipt != "" && ack.Receipt != "received" && ack.Receipt != "applied" {
		return errors.New("unsupported traffic receipt state")
	}
	if j.state.Pending == nil || ack.Stream != j.state.Stream || ack.Sequence != j.state.Pending.Sequence {
		return nil
	}
	old := j.state.Pending
	j.state.Pending = nil
	if e := j.persist(); e != nil {
		if diagnostics.Enabled.Load() {
			j.observed.ackPersistErrors.Add(1)
		}
		var committed journalCommitError
		if !errors.As(e, &committed) {
			j.state.Pending = old
			j.journalBytes = len(mustJSON(j.state))
			j.refreshStorage(j.journalBytes, e)
		}
		return e
	}
	if diagnostics.Enabled.Load() {
		j.observed.ackCount.Add(1)
		if !j.pendingSince.IsZero() {
			j.observed.ackLastMS.Store(time.Since(j.pendingSince).Milliseconds())
		}
	}
	j.pendingSince = time.Time{}
	j.refreshStorage(j.journalBytes, nil)
	return nil
}
func (j *trafficJournal) close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	j.closed = true
	j.health.Store(&trafficStorageHealth{Reason: "closed"})
	if j.release != nil {
		return j.release()
	}
	return nil
}
func trafficBaseDirectory(config NodeConfig) (string, error) {
	if config.StateDir != "" {
		if !filepath.IsAbs(config.StateDir) {
			return "", fmt.Errorf("state directory must be absolute")
		}
		return config.StateDir, nil
	}
	var base string
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		base = "/var/lib/hyperrelay/state"
	} else if runtime.GOOS == "windows" {
		cache, e := os.UserCacheDir()
		if e != nil {
			return "", e
		}
		base = filepath.Join(cache, "hyperrelay", "state")
	} else {
		base = os.Getenv("XDG_STATE_HOME")
		if base == "" {
			home, e := os.UserHomeDir()
			if e != nil {
				current, lookup := user.Current()
				if lookup != nil {
					return "", lookup
				}
				home = current.HomeDir
			}
			base = filepath.Join(home, ".local", "state")
		}
		base = filepath.Join(base, "hyperrelay")
	}
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("state directory must be absolute")
	}
	return base, nil
}

func trafficDirectory(config NodeConfig) (string, error) {
	base, err := trafficBaseDirectory(config)
	if err != nil || config.StateDir != "" {
		return base, err
	}
	identity := sha256.Sum256([]byte(config.MasterURL + "\x00" + config.Token))
	return filepath.Join(base, hex.EncodeToString(identity[:16])), nil
}

// groupTrafficDirectory derives a token-independent state directory per (MasterURL, groupID)
// so token rotation on the same host keeps the existing ledger intact.
func groupTrafficDirectory(config NodeConfig, groupID uint) (string, error) {
	base, err := trafficBaseDirectory(config)
	if err != nil || config.StateDir != "" {
		return base, err
	}
	origin := strings.TrimRight(config.MasterURL, "/")
	identity := sha256.Sum256([]byte(origin + "\x00group\x00" + strconv.FormatUint(uint64(groupID), 10)))
	return filepath.Join(base, hex.EncodeToString(identity[:16])), nil
}

func adoptLegacyGroupDirectory(base, masterURL string, groupID uint, target string) {
	if _, err := os.Stat(filepath.Join(target, "traffic.json")); err == nil {
		return
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	originSum := sha256.Sum256([]byte(strings.TrimRight(masterURL, "/")))
	originID := hex.EncodeToString(originSum[:])
	bestDir := ""
	var bestSeq uint64
	var bestPending bool
	var bestMod time.Time
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		cand := filepath.Join(base, entry.Name())
		if cand == target {
			continue
		}
		ownerData, err := readLedgerFile(filepath.Join(cand, "traffic.owner.json"), 4096)
		if err != nil {
			continue
		}
		var owner trafficOwner
		if json.Unmarshal(ownerData, &owner) != nil || owner.Version != 1 || owner.Node != groupID || owner.Origin != originID {
			continue
		}
		journalPath := filepath.Join(cand, "traffic.json")
		info, err := os.Lstat(journalPath)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := readLedgerFile(journalPath, trafficJournalLimit)
		if err != nil || isMigrationFence(data) {
			continue
		}
		var st trafficJournalState
		if json.Unmarshal(data, &st) != nil || validateTrafficState(&st) != nil {
			continue
		}
		hasPending := st.Pending != nil
		if bestDir == "" || st.Sequence > bestSeq ||
			(st.Sequence == bestSeq && hasPending && !bestPending) ||
			(st.Sequence == bestSeq && hasPending == bestPending && info.ModTime().After(bestMod)) {
			bestDir, bestSeq, bestPending, bestMod = cand, st.Sequence, hasPending, info.ModTime()
		}
	}
	if bestDir != "" {
		_, _ = MigrateTrafficState(bestDir, target)
	}
}

func validateTrafficState(state *trafficJournalState) error {
	decoded, e := hex.DecodeString(state.Stream)
	if e != nil || len(decoded) != 16 {
		return errors.New("invalid traffic journal stream")
	}
	if state.Backlog == nil {
		state.Backlog = make(map[uint]uint64)
	}
	if state.Sequence > math.MaxInt64 || (state.Pending != nil && (state.Pending.Stream != state.Stream || state.Pending.Sequence != state.Sequence || state.Sequence == 0)) {
		return errors.New("invalid pending traffic identity")
	}
	if len(state.Backlog) > trafficBacklogLimit {
		return errors.New("traffic backlog exceeds key limit")
	}
	for id, n := range state.Backlog {
		if id == 0 || n > math.MaxInt64 {
			return errors.New("invalid traffic backlog")
		}
	}
	if batch := state.Pending; batch != nil {
		if len(batch.Stats) > 4096 {
			return errors.New("invalid pending traffic size")
		}
		seen := make(map[uint]bool, len(batch.Stats))
		var total uint64
		for _, item := range batch.Stats {
			if item.RuleID == 0 || item.Bytes == 0 || item.Bytes > math.MaxInt64-total || seen[item.RuleID] {
				return errors.New("invalid pending traffic totals")
			}
			seen[item.RuleID] = true
			total += item.Bytes
		}
	}
	return nil
}
