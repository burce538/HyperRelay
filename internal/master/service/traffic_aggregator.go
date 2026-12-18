package service

import (
	"encoding/json"
	"errors"
	"hyperrelay/pkg/meter"
	"math"
	"sync"
	"time"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// TrafficAggregator 内存流量聚合器 (将高频节点流量上报缓冲在内存，定时批量合并落库，彻底消除 SQLite 锁库)
type TrafficAggregator struct {
	ruleDeltas meter.Counters
	dgDeltas   meter.Counters
	flushSec   time.Duration
	stopChan   chan struct{}
	doneChan   chan struct{}
	running    bool
	mu         sync.Mutex
	flushMu    sync.Mutex
}

var GlobalTrafficAggregator = NewTrafficAggregator(5 * time.Second)

// NewTrafficAggregator 创建指定刷盘周期的流量聚合器
func NewTrafficAggregator(flushInterval time.Duration) *TrafficAggregator {
	if flushInterval < time.Second {
		flushInterval = 5 * time.Second
	}
	return &TrafficAggregator{
		flushSec: flushInterval,
		stopChan: make(chan struct{}),
		doneChan: make(chan struct{}),
	}
}

// Start 启动后台定期刷盘 Worker
func (a *TrafficAggregator) Start() {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return
	}
	a.running = true
	a.stopChan = make(chan struct{})
	a.doneChan = make(chan struct{})
	a.mu.Unlock()

	logrus.Infof("[TrafficAggregator] 内存流量聚合器已启动，批量落库周期: %v", a.flushSec)

	go func() {
		ticker := time.NewTicker(a.flushSec)
		defer ticker.Stop()
		defer close(a.doneChan)

		for {
			select {
			case <-ticker.C:
				a.Flush()
			case <-a.stopChan:
				a.Flush()
				return
			}
		}
	}()
}

// Stop 停止聚合器并在退出前执行最后一次全量刷盘
func (a *TrafficAggregator) Stop() {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		return
	}
	a.running = false
	close(a.stopChan)
	a.mu.Unlock()

	<-a.doneChan
	logrus.Info("[TrafficAggregator] 内存流量聚合器已停止，尚未处理的持久批次将在重启后继续处理。")
}

// RecordTraffic 接收节点流量增量并进行纯内存原子累加 (无锁、无 DB 开销)
func (a *TrafficAggregator) RecordTraffic(ruleID, inboundDGID uint, n uint64) {
	a.ruleDeltas.Add(ruleID, n)
	a.dgDeltas.Add(inboundDGID, n)
}

// Flush 执行聚合刷盘操作：提取所有内存增量，批量合并写入数据库
func (a *TrafficAggregator) Flush() {
	span := masterStage.apply.Begin()
	defer span.End()
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	ruleBatch, dgBatch := a.ruleDeltas.Drain(), a.dgDeltas.Drain()
	for id, n := range ruleBatch {
		if n > math.MaxInt64 {
			logrus.Errorf("[TrafficAggregator] 丢弃超范围旧协议规则流量增量 rule=%d bytes=%d", id, n)
			delete(ruleBatch, id)
		}
	}
	for id, n := range dgBatch {
		if n > math.MaxInt64 {
			logrus.Errorf("[TrafficAggregator] 丢弃超范围旧协议设备组流量增量 dg=%d bytes=%d", id, n)
			delete(dgBatch, id)
		}
	}
	committed := false
	requeueLegacy := true
	appliedBatches := 0
	defer func() {
		if !committed && requeueLegacy {
			for id, n := range ruleBatch {
				a.ruleDeltas.Add(id, n)
			}
			for id, n := range dgBatch {
				a.dgDeltas.Add(id, n)
			}
		}
	}()
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		entries, e := legacyTrafficEntries(tx, ruleBatch)
		if e != nil {
			return e
		}
		var inbox []model.TrafficInbox
		if e = tx.Where("applied = ?", false).Order("created_at ASC").Limit(16).Find(&inbox).Error; e != nil {
			return e
		}
		selected := inbox[:0]
		for _, batch := range inbox {
			var items []trafficEntry
			if e = json.Unmarshal([]byte(batch.Entries), &items); e != nil {
				return e
			}
			if len(entries) > 0 && len(entries)+len(items) > 4096 {
				break
			}
			entries = append(entries, items...)
			selected = append(selected, batch)
		}
		inbox = selected
		if e = applyTrafficEntries(tx, entries); e != nil {
			return e
		}
		streams := make(map[model.TrafficStream]bool)
		for _, batch := range inbox {
			if e = tx.Model(&model.TrafficInbox{}).Where("device_group_id = ? AND stream = ? AND sequence = ?", batch.DeviceGroupID, batch.Stream, batch.Sequence).Update("applied", true).Error; e != nil {
				return e
			}
			streams[model.TrafficStream{DeviceGroupID: batch.DeviceGroupID, Stream: batch.Stream}] = true
		}
		for stream := range streams {
			if e = compactTrafficStream(tx, stream.DeviceGroupID, stream.Stream); e != nil {
				return e
			}
		}
		if e = compactTrafficReceipts(tx); e != nil {
			return e
		}
		appliedBatches = len(inbox)
		return nil
	})
	if err != nil {
		if errors.Is(err, errTrafficCounterOverflow) && len(ruleBatch) > 0 {
			requeueLegacy = false
			logrus.Error("[TrafficAggregator] 检测到旧协议流量增量溢出，已丢弃毒化旧批次以保护全站计费队列")
			return
		}
		if diagnostics.Enabled.Load() {
			masterTrafficObservations.applyErrors.Add(1)
		}
		logrus.WithField("category", model.DatabaseErrorKind(err)).Error("[TrafficAggregator] 事务或读取失败，持久批次保留，旧协议增量重新入队")
		return
	}
	committed = true
	if diagnostics.Enabled.Load() {
		masterTrafficObservations.appliedBatches.Add(uint64(appliedBatches))
	}
	a.enforceQuotas()
}

func (a *TrafficAggregator) enforceQuotas() {
	dueUsers := model.DB.Model(&model.User{}).Select("id").Where(renewalDueSQL, time.Now().Unix())
	var rules []model.ForwardRule
	if err := model.DB.Select("id", "device_group_in", "device_group_out").
		Where("uid IN (?) AND (paused = ? OR paused IS NULL)", dueUsers, false).Find(&rules).Error; err != nil {
		logrus.Error("配额检查读取失败，下一周期重试")
		return
	}
	pushed := make(map[[2]int64]bool)
	for _, r := range rules {
		route := [2]int64{r.DeviceGroupIn, r.DeviceGroupOut}
		if pushed[route] {
			continue
		}
		status, online := GlobalNodeManager.GetRuleSyncStatus(uint(r.DeviceGroupIn))
		if !online {
			continue
		}
		rulePausedIn := func(results []protocol.RuleApplyResult) bool {
			for _, result := range results {
				if result.RuleID == r.ID {
					return result.State == "paused"
				}
			}
			return false
		}
		needsPush := false
		if len(status.Instances) > 0 {
			for _, inst := range status.Instances {
				if !rulePausedIn(inst.Results) {
					needsPush = true
					break
				}
			}
		} else {
			needsPush = !rulePausedIn(status.Results)
		}
		if needsPush {
			GlobalNodeManager.PushRulesForForwardRule(&r)
			pushed[route] = true
		}
	}
}
