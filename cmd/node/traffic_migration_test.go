package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTrafficMigrationCLIWithoutControlCredentials(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "from"), filepath.Join(root, "to")
	if e := os.Mkdir(from, 0700); e != nil {
		t.Fatal(e)
	}
	state := map[string]any{"stream": "0123456789abcdef0123456789abcdef", "sequence": 1, "pending": map[string]any{"stream": "0123456789abcdef0123456789abcdef", "sequence": 1, "stats": []map[string]any{{"rule_id": 1, "bytes": 100}}}, "backlog": map[string]int{"2": 23}}
	data, _ := json.Marshal(state)
	if e := os.WriteFile(filepath.Join(from, "traffic.json"), data, 0600); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	if e := runTrafficMigration([]string{"-from", from, "-to", to}, &out); e != nil {
		t.Fatal(e)
	}
	var result struct {
		SourceFenced bool   `json:"source_fenced"`
		Sequence     uint64 `json:"sequence"`
	}
	if e := json.Unmarshal(out.Bytes(), &result); e != nil || !result.SourceFenced || result.Sequence != 1 {
		t.Fatal("CLI result invalid", e)
	}
}
