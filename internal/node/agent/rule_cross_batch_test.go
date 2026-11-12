package agent

import (
	"context"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
)

func TestRF02LaterBatchUpdatesIndependentExistingRule(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	second := first
	second.ID, second.ListenPort = 2, policyFreePort(t)
	for _, r := range pm.SyncRules([]protocol.RuleItem{first, second}) {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first, second)
	rf02WaitEntered(t, entered)
	second.ListenPort = policyFreePort(t)
	rf02ControlSend(t, conn, 2, first, second)
	rf02ControlReceipt(t, a, conn)
	rf02WaitListener(t, second.ListenPort)
	select {
	case <-acks:
		t.Fatal("unfinished retirement was acknowledged complete")
	default:
	}
	unblock()
	rf02ControlWaitACK(t, acks, 2)
}

func TestRF02LaterBatchPreservesUserBudgetBarrier(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	second := first
	second.ID, second.ListenPort = 2, policyFreePort(t)
	pm.SyncRules([]protocol.RuleItem{first, second})
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first, second)
	rf02WaitEntered(t, entered)
	first.UserLimits.ConnectionLimit = 1
	second.UserLimits.ConnectionLimit = 1
	second.ListenPort = policyFreePort(t)
	third := second
	third.ID, third.UserID, third.ListenPort = 3, 8, policyFreePort(t)
	rf02ControlSend(t, conn, 2, first, second, third)
	rf02ControlReceipt(t, a, conn)
	rf02WaitListener(t, third.ListenPort)
	pm.mu.RLock()
	early := pm.rules[second.ID] != nil || pm.preparing[second.ID] != nil
	pm.mu.RUnlock()
	if early {
		t.Fatal("replacement user budget bypassed an older live consumer")
	}
	unblock()
	rf02ControlWaitACK(t, acks, 2)
	rf02WaitListener(t, second.ListenPort)
}

func TestRF02LaterBatchPreservesPortRetirement(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first)
	rf02WaitEntered(t, entered)
	second := first
	second.ID, second.Paused = 2, false
	third := second
	third.ID, third.ListenPort = 3, policyFreePort(t)
	rf02ControlSend(t, conn, 2, first, second, third)
	rf02ControlReceipt(t, a, conn)
	rf02WaitListener(t, third.ListenPort)
	pm.mu.RLock()
	early := pm.rules[second.ID] != nil || pm.preparing[second.ID] != nil
	pm.mu.RUnlock()
	if early {
		t.Fatal("listener ownership transferred before actual retirement")
	}
	unblock()
	rf02ControlWaitACK(t, acks, 2)
	rf02WaitListener(t, second.ListenPort)
}

func TestRF02LatePreparedRuntimeNeverPublishesOverNewerPlan(t *testing.T) {
	for _, mode := range []string{"pause", "delete"} {
		t.Run(mode, func(t *testing.T) {
			pm := NewPortManager()
			ctx, cancel := context.WithCancel(context.Background())
			prepared := make(chan *RunningRule, 1)
			release := make(chan struct{})
			closeEntered := make(chan struct{})
			closeRelease := make(chan struct{})
			var buildOnce, releaseOnce, closeOnce sync.Once
			releaseBuild := func() { releaseOnce.Do(func() { close(release) }) }
			releaseClose := func() { closeOnce.Do(func() { close(closeRelease) }) }
			builder := func(item protocol.RuleItem, parent *forwarder.RulePolicy) (*RunningRule, error) {
				r, err := pm.buildStagedRule(item, parent)
				if err == nil && !item.Paused {
					buildOnce.Do(func() { prepared <- r; <-release })
				}
				return r, err
			}
			d := newRuleReconciler(pm, ctx, builder)
			wake := make(chan struct{}, 1)
			updates := make(chan *rulePlan, 1)
			taken := make(chan struct{}, 1)
			d.wake = wake
			d.next = func() *rulePlan {
				select {
				case p := <-updates:
					taken <- struct{}{}
					return p
				default:
					return nil
				}
			}
			completed := make(chan *rulePlan, 2)
			d.complete = func(p *rulePlan, _ []protocol.RuleApplyResult) { completed <- p }
			item := protocol.RuleItem{ID: 1, ListenPort: policyFreePort(t), Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 9}
			done := make(chan struct{})
			go func() { d.run(&rulePlan{ctx: ctx, items: []protocol.RuleItem{item}, value: 1}); close(done) }()
			t.Cleanup(func() {
				cancel()
				releaseBuild()
				releaseClose()
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Error("coordinator did not terminate")
				}
				pm.CloseAll()
			})
			var old *RunningRule
			select {
			case old = <-prepared:
			case <-time.After(time.Second):
				t.Fatal("builder did not prepare")
			}
			old.outboundClose = func() error { close(closeEntered); <-closeRelease; return nil }
			next := &rulePlan{ctx: ctx, value: 2}
			if mode == "pause" {
				paused := item
				paused.Paused = true
				next.items = []protocol.RuleItem{paused}
			}
			updates <- next
			wake <- struct{}{}
			<-taken
			releaseBuild()
			select {
			case <-closeEntered:
			case <-time.After(time.Second):
				t.Fatal("obsolete candidate was not retired")
			}
			select {
			case <-completed:
				t.Fatal("late prepared resources acknowledged before real close")
			default:
			}
			pm.mu.RLock()
			live := pm.rules[item.ID]
			pm.mu.RUnlock()
			if live == old {
				t.Fatal("obsolete prepared generation entered live registry")
			}
			releaseClose()
			select {
			case p := <-completed:
				if p != next {
					t.Fatal("old desired state acknowledged")
				}
			case <-time.After(time.Second):
				t.Fatal("new state did not settle")
			}
			<-done
			c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(item.ListenPort)), 50*time.Millisecond)
			if err == nil {
				c.Close()
				t.Fatal("obsolete listener survived")
			}
		})
	}
}

func TestRF02ControlNameRefreshDoesNotRepeatedlyRetireNewRuntime(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	second := first
	second.ID, second.ListenPort = 2, policyFreePort(t)
	pm.SyncRules([]protocol.RuleItem{first, second})
	var oldClosed atomic.Int32
	pm.rules[second.ID].outboundClose = func() error { oldClosed.Add(1); return nil }
	a, conn, acks := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first, second)
	rf02WaitEntered(t, entered)
	second.ListenPort = policyFreePort(t)
	rf02ControlSend(t, conn, 2, first, second)
	rf02ControlReceipt(t, a, conn)
	rf02WaitListener(t, second.ListenPort)
	pm.mu.RLock()
	generation := pm.rules[second.ID].instance
	pm.mu.RUnlock()
	second.Name = "renamed"
	rf02ControlSend(t, conn, 3, first, second)
	rf02ControlReceipt(t, a, conn)
	unblock()
	rf02ControlWaitACK(t, acks, 3)
	pm.mu.RLock()
	same := pm.rules[second.ID].instance == generation
	pm.mu.RUnlock()
	if !same || oldClosed.Load() != 1 {
		t.Fatal("already satisfied restart barrier was replayed")
	}
}

func TestRF02BlockedCleanupBoundsAdditionalInstances(t *testing.T) {
	pm, first, entered, releaseFirst := rf02BlockedRule(t)
	releaseOthers := make(chan struct{})
	var once sync.Once
	unblock := func() { releaseFirst(); once.Do(func() { close(releaseOthers) }) }
	a, conn, _ := rf02ControlFixture(t, pm, unblock)
	first.Paused = true
	rf02ControlSend(t, conn, 1, first)
	rf02WaitEntered(t, entered)
	ports := map[int]bool{first.ListenPort: true}
	newItem := func(version uint64) protocol.RuleItem {
		item := first
		item.ID, item.Paused = uint(version+100), false
		for {
			item.ListenPort = policyFreePort(t)
			if !ports[item.ListenPort] {
				ports[item.ListenPort] = true
				return item
			}
		}
	}
	for version := uint64(2); version <= uint64(maxUnreclaimedRuleInstances); version++ {
		item := newItem(version)
		rf02ControlSend(t, conn, version, first, item)
		rf02ControlReceipt(t, a, conn)
		rf02WaitListener(t, item.ListenPort)
		pm.mu.Lock()
		pm.rules[item.ID].outboundClose = func() error { <-releaseOthers; return nil }
		pm.mu.Unlock()
	}
	version := uint64(maxUnreclaimedRuleInstances + 1)
	extra := newItem(version)
	rf02ControlSend(t, conn, version, first, extra)
	rf02ControlReceipt(t, a, conn)
	extra.Name = "refresh"
	version++
	rf02ControlSend(t, conn, version, first, extra)
	rf02ControlReceipt(t, a, conn)
	deadline := time.Now().Add(time.Second)
	for {
		a.ruleControl.mu.Lock()
		taken := a.ruleControl.current != nil && a.ruleControl.current.version == version
		a.ruleControl.mu.Unlock()
		if taken {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("coordinator did not accept the bounded pending plan")
		}
		time.Sleep(time.Millisecond)
	}
	pm.mu.RLock()
	early := pm.rules[extra.ID] != nil || pm.preparing[extra.ID] != nil
	retained := len(pm.retiring)
	pm.mu.RUnlock()
	if early || retained < maxUnreclaimedRuleInstances {
		t.Fatalf("cleanup backlog did not bound new preparation: started=%v retained=%d", early, retained)
	}
}
