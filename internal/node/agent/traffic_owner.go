package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hyperrelay/pkg/protocol"
	"os"
	"path/filepath"
	"strings"
)

type trafficOwner struct {
	Version int    `json:"version"`
	Master  string `json:"master"`
	Node    uint   `json:"node"`
	Origin  string `json:"origin"`
}

func (j *trafficJournal) bindOwner(auth protocol.AuthRespPayload, origin string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	fail := func(e error) error { j.ownerBlocked = true; j.refreshStorage(j.journalBytes, nil); return e }
	path := filepath.Join(filepath.Dir(j.path), "traffic.owner.json")
	data, e := readLedgerFile(path, 4096)
	exists := e == nil
	var previous trafficOwner
	if exists {
		if json.Unmarshal(data, &previous) != nil || previous.Version != 1 || previous.Node == 0 || len(previous.Master) != 32 {
			return fail(errors.New("invalid traffic owner sidecar"))
		}
	} else if !os.IsNotExist(e) {
		return fail(e)
	}
	hash := sha256.Sum256([]byte(strings.TrimRight(origin, "/")))
	originID := hex.EncodeToString(hash[:])
	if auth.TrafficVersion < 2 {
		if exists && (auth.NodeID != previous.Node || previous.Origin != originID) {
			return fail(errors.New("legacy control cannot confirm changed traffic owner"))
		}
		j.ownerBlocked = false
		j.refreshStorage(j.journalBytes, nil)
		return nil
	}
	if b, e := hex.DecodeString(auth.TrafficOwner); e != nil || len(b) != 16 || auth.NodeID == 0 {
		return fail(errors.New("missing traffic owner binding"))
	}
	if exists && (previous.Node != auth.NodeID || previous.Master != auth.TrafficOwner) {
		return fail(errors.New("traffic state belongs to another owner"))
	}
	if j.state.Sequence < auth.TrafficAppliedThrough {
		return fail(errors.New("traffic state is older than Master applied watermark"))
	}
	current := trafficOwner{Version: 1, Master: auth.TrafficOwner, Node: auth.NodeID, Origin: originID}
	encoded, _ := json.Marshal(current)
	if !exists || string(encoded) != string(data) {
		if e := writeLedgerFile(path, encoded); e != nil {
			return fail(e)
		}
	}
	j.ownerBlocked = false
	j.refreshStorage(j.journalBytes, nil)
	return nil
}
