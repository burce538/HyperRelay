package service

import (
	"testing"
	"time"
)

func TestTrafficAggregator_RecordAndCollect(t *testing.T) {
	agg := NewTrafficAggregator(1 * time.Second)

	agg.RecordTraffic(101, 10, 1024)
	agg.RecordTraffic(101, 10, 2048)
	agg.RecordTraffic(102, 10, 4096)
	agg.RecordTraffic(101, 20, 512)

	// 验证规则增量原子累加
	val101, ok := agg.ruleDeltas.Value(uint(101))
	if !ok || val101 != 1024+2048+512 {
		t.Fatalf("unexpected rule 101 traffic: %v", val101)
	}

	val102, ok := agg.ruleDeltas.Value(uint(102))
	if !ok || val102 != 4096 {
		t.Fatalf("unexpected rule 102 traffic: %v", val102)
	}

	// 验证设备组增量原子累加
	valDG10, ok := agg.dgDeltas.Value(uint(10))
	if !ok || valDG10 != 1024+2048+4096 {
		t.Fatalf("unexpected DG 10 traffic: %v", valDG10)
	}

	valDG20, ok := agg.dgDeltas.Value(uint(20))
	if !ok || valDG20 != 512 {
		t.Fatalf("unexpected DG 20 traffic: %v", valDG20)
	}
}
