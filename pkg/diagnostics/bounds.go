package diagnostics

import "encoding/json"

const MaxSnapshotBytes = 1 << 20

// Details are expendable, never ledger entries. Totals/partial flags survive.
func BoundSnapshot(s *Snapshot) {
	if s == nil || !s.Enabled {
		return
	}
	if s.Collection == nil {
		s.Collection = &CollectionStats{}
	}
	for {
		b, e := json.Marshal(s)
		if e == nil && len(b) <= MaxSnapshotBytes {
			return
		}
		if len(s.Rules) == 0 && len(s.Pools) == 0 {
			head := NewSnapshot(s.BootID)
			head.SampledAtMS = s.SampledAtMS
			head.Collection = &CollectionStats{Missing: []string{"details_budget"}, RulesTruncated: s.RulesTotal > 0, PoolsTruncated: s.PoolsTotal > 0}
			head.RulesTotal = s.RulesTotal
			head.PoolsTotal = s.PoolsTotal
			*s = *head
			return
		}
		if len(s.Rules) > 0 {
			s.Rules = s.Rules[:len(s.Rules)/2]
			s.Collection.RulesTruncated = true
		}
		if len(s.Pools) > 0 {
			s.Pools = s.Pools[:len(s.Pools)/2]
			s.Collection.PoolsTruncated = true
		}
	}
}
