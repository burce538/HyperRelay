package tunnel

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
)

// mockClient 用于单测的模拟 Client
type mockClient struct {
	closed bool
	mu     sync.Mutex
}

func (m *mockClient) OpenStream(targetHost string, targetPort int) (net.Conn, error) {
	return nil, fmt.Errorf("mock OpenStream")
}

func (m *mockClient) OpenPacketStream(targetHost string, targetPort int) (net.Conn, error) {
	return nil, fmt.Errorf("mock OpenPacketStream")
}

func (m *mockClient) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func TestSharedManager_AcquireAndRelease(t *testing.T) {
	mgr := &SharedManager{
		clients: make(map[string]*SharedClientEntry),
	}

	key := sharedClientKey("testproto", "127.0.0.1:28888", 1, nil, ClientOptions{})
	mc := &mockClient{}

	mgr.mu.Lock()
	entry := &SharedClientEntry{
		client:   mc,
		refCount: 0,
		key:      key,
	}
	mgr.clients[key] = entry
	mgr.mu.Unlock()

	// 规则 1 借用
	c1, rel1, err := mgr.AcquireClient("testproto", "127.0.0.1:28888", 1)
	if err != nil {
		t.Fatalf("acquire c1 failed: %v", err)
	}
	if c1 != mc {
		t.Fatalf("expected c1 to be mc")
	}
	if entry.refCount != 1 {
		t.Fatalf("expected refCount 1, got %d", entry.refCount)
	}

	// 规则 2 借用同一出口
	c2, rel2, err := mgr.AcquireClient("testproto", "127.0.0.1:28888", 1)
	if err != nil {
		t.Fatalf("acquire c2 failed: %v", err)
	}
	if c2 != c1 {
		t.Fatalf("expected c2 to reuse c1")
	}
	if entry.refCount != 2 {
		t.Fatalf("expected refCount 2, got %d", entry.refCount)
	}

	// 规则 1 释放
	rel1()
	if entry.refCount != 1 {
		t.Fatalf("expected refCount 1, got %d", entry.refCount)
	}
	if mc.closed {
		t.Fatalf("client should not be closed yet")
	}

	// 规则 2 释放
	rel2()
	if !mc.closed {
		t.Fatalf("client should be closed when refCount reaches 0")
	}

	mgr.mu.Lock()
	_, exists := mgr.clients[key]
	mgr.mu.Unlock()
	if exists {
		t.Fatalf("entry should be removed from map after release to 0")
	}
}

func (m *mockClient) OpenStreamContext(_ context.Context, h string, p int) (net.Conn, error) {
	return m.OpenStream(h, p)
}
func (m *mockClient) OpenPacketStreamContext(_ context.Context, h string, p int) (net.Conn, error) {
	return m.OpenPacketStream(h, p)
}
