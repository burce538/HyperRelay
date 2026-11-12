package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hyperrelay/pkg/storage"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type migrationFence struct {
	Migration int    `json:"migration"`
	Peer      string `json:"peer"`
	Kind      string `json:"kind"`
	Digest    string `json:"digest"`
}
type migrationIntent struct {
	Version                       int `json:"version"`
	From, To, Digest, OwnerDigest string
}
type TrafficMigrationResult struct {
	Sequence     uint64 `json:"sequence"`
	StreamHash   string `json:"stream_hash"`
	SourceFenced bool   `json:"source_fenced"`
	Bytes        int    `json:"bytes"`
}

func isMigrationFence(data []byte) bool {
	var f migrationFence
	return json.Unmarshal(data, &f) == nil && f.Migration == 1
}
func ledgerDigest(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func decodeLedger(data []byte) (trafficJournalState, error) {
	var s trafficJournalState
	if isMigrationFence(data) {
		return s, errors.New("fenced source")
	}
	if e := json.Unmarshal(data, &s); e != nil {
		return s, e
	}
	return s, validateTrafficState(&s)
}

// Both services must be stopped. Locks cover both paths; the source becomes an
// invalid legacy journal before the destination becomes live. No copies can be
// active together, and interruption can be resumed from the durable transfer.
func MigrateTrafficState(from, to string) (TrafficMigrationResult, error) {
	return migrateTrafficState(from, to, nil)
}
func migrateTrafficState(from, to string, after func(string) error) (result TrafficMigrationResult, err error) {
	if !filepath.IsAbs(from) || !filepath.IsAbs(to) {
		return result, errors.New("migration requires absolute directories")
	}
	from, to = filepath.Clean(from), filepath.Clean(to)
	if from == to {
		return result, errors.New("migration source and destination must differ")
	}
	nested := func(parent, child string) bool {
		rel, e := filepath.Rel(parent, child)
		return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if nested(from, to) || nested(to, from) {
		return result, errors.New("nested state directories not supported")
	}
	if info, e := os.Stat(from); e != nil || !info.IsDir() {
		return result, errors.New("source directory unavailable")
	}
	if e := makeLedgerDirectory(to); e != nil {
		return result, e
	}
	for _, p := range []string{from, to} {
		resolved, e := filepath.EvalSymlinks(p)
		if e != nil || resolved != p {
			return result, errors.New("migration refuses aliased directories")
		}
	}
	paths := []string{from, to}
	sort.Strings(paths)
	var release []func() error
	defer func() {
		for i := len(release) - 1; i >= 0; i-- {
			_ = release[i]()
		}
	}()
	for _, p := range paths {
		r, e := lockTrafficJournal(filepath.Join(p, "traffic.lock"))
		if e != nil {
			return result, errors.New("traffic state is active; stop both writers before migration")
		}
		release = append(release, r)
	}
	source := filepath.Join(from, "traffic.json")
	dest := filepath.Join(to, "traffic.json")
	data, e := readLedgerFile(source, trafficJournalLimit)
	if e != nil {
		return result, e
	}
	var fence migrationFence
	fenced := isMigrationFence(data)
	intentPath := filepath.Join(to, "traffic.transfer.json")
	stagePath := filepath.Join(to, "traffic.transfer.data")
	ownerStage := filepath.Join(to, "traffic.transfer.owner")
	var owner []byte
	if fenced {
		_ = json.Unmarshal(data, &fence)
		if fence.Kind != "source" || fence.Peer != to {
			return result, errors.New("source fenced for a different migration")
		}
		meta, e := readLedgerFile(intentPath, 16384)
		if e != nil {
			return result, e
		}
		var intent migrationIntent
		if json.Unmarshal(meta, &intent) != nil || intent.Version != 1 || intent.From != from || intent.To != to || intent.Digest != fence.Digest {
			return result, errors.New("migration recovery identity mismatch")
		}
		data, e = readLedgerFile(stagePath, trafficJournalLimit)
		if e != nil || ledgerDigest(data) != intent.Digest {
			return result, errors.New("migration recovery checksum mismatch")
		}
		if intent.OwnerDigest != "" {
			owner, e = readLedgerFile(ownerStage, 4096)
			if e != nil || ledgerDigest(owner) != intent.OwnerDigest {
				return result, errors.New("migration owner checksum mismatch")
			}
		}
	} else {
		if _, e := decodeLedger(data); e != nil {
			return result, e
		}
		owner, e = readLedgerFile(filepath.Join(from, "traffic.owner.json"), 4096)
		if os.IsNotExist(e) {
			owner = nil
		} else if e != nil {
			return result, e
		}
	}
	if len(owner) > 0 {
		var o trafficOwner
		if json.Unmarshal(owner, &o) != nil || o.Version != 1 || o.Node == 0 || len(o.Master) != 32 {
			return result, errors.New("invalid source owner sidecar")
		}
	}
	state, e := decodeLedger(data)
	if e != nil {
		return result, e
	}
	digest := ledgerDigest(data)
	if existing, e := readLedgerFile(dest, trafficJournalLimit); e == nil {
		if isMigrationFence(existing) {
			var f migrationFence
			_ = json.Unmarshal(existing, &f)
			if f.Peer != from {
				return result, errors.New("destination fenced for another owner")
			}
		}
		if !isMigrationFence(existing) {
			s, e := decodeLedger(existing)
			if e != nil {
				return result, e
			}
			if !(s.Sequence == 0 && s.Pending == nil && len(s.Backlog) == 0) && !(fenced && ledgerDigest(existing) == digest) {
				return result, errors.New("destination already contains traffic; merging is forbidden")
			}
		}
	} else if !os.IsNotExist(e) {
		return result, e
	}
	if targetOwner, e := readLedgerFile(filepath.Join(to, "traffic.owner.json"), 4096); e == nil {
		var a, b trafficOwner
		if len(owner) == 0 || json.Unmarshal(owner, &a) != nil || json.Unmarshal(targetOwner, &b) != nil || a.Master != b.Master || a.Node != b.Node {
			return result, errors.New("destination belongs to a different traffic owner")
		}
	} else if !os.IsNotExist(e) {
		return result, e
	}
	space, e := storage.Probe(dest)
	if e != nil || space.ReadOnly || space.Available < uint64(len(data)*3+65536) {
		return result, errors.New("insufficient destination storage for migration")
	}
	step := func(stage string) error {
		if after != nil {
			return after(stage)
		}
		return nil
	}
	if !fenced {
		marker, _ := json.Marshal(migrationFence{Migration: 1, Peer: from, Kind: "destination", Digest: digest})
		if e := writeLedgerFile(dest, marker); e != nil {
			return result, e
		}
		if e := writeLedgerFile(stagePath, data); e != nil {
			return result, e
		}
		intent := migrationIntent{Version: 1, From: from, To: to, Digest: digest}
		if len(owner) > 0 {
			intent.OwnerDigest = ledgerDigest(owner)
			if e := writeLedgerFile(ownerStage, owner); e != nil {
				return result, e
			}
		}
		meta, _ := json.Marshal(intent)
		if e := writeLedgerFile(intentPath, meta); e != nil {
			return result, e
		}
		if e := step("prepared"); e != nil {
			return result, e
		}
		marker, _ = json.Marshal(migrationFence{Migration: 1, Peer: to, Kind: "source", Digest: digest})
		if e := writeLedgerFile(source, marker); e != nil {
			return result, e
		}
		if e := step("source_fenced"); e != nil {
			return result, e
		}
	}
	if len(owner) > 0 {
		if e := writeLedgerFile(filepath.Join(to, "traffic.owner.json"), owner); e != nil {
			return result, e
		}
	}
	if e := writeLedgerFile(dest, data); e != nil {
		return result, e
	}
	if e := step("published"); e != nil {
		return result, e
	}
	return TrafficMigrationResult{Sequence: state.Sequence, StreamHash: ledgerDigest([]byte(state.Stream)), SourceFenced: true, Bytes: len(data)}, nil
}
