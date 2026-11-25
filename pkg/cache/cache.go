package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
)

// ErrNil is returned when a key does not exist.
var ErrNil = errors.New("cache: nil")

// Cache 定义统一缓存接口，支持分布式 Redis 与本地内存双模
type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Take(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) error
	Del(ctx context.Context, keys ...string) error
	Exists(ctx context.Context, keys ...string) (bool, error)
	Type() string
	LPush(ctx context.Context, key string, values ...interface{}) error
	RPop(ctx context.Context, key string) (string, error)
	LLen(ctx context.Context, key string) (int64, error)
}

// Config Redis 缓存配置
type Config struct {
	Enabled  bool   `yaml:"enabled"`
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

var (
	GlobalCache Cache
	once        sync.Once
)

// NewCache 根据配置创建缓存实例（带连接检查与平滑降级）
func NewCache(cfg Config) Cache {
	if cfg.Enabled && cfg.Addr != "" {
		rCache, err := newRedisCache(cfg)
		if err == nil {
			logrus.Infof("[Cache] Redis 缓存引擎连接成功: %s (DB: %d)", cfg.Addr, cfg.DB)
			return rCache
		}
		logrus.Warnf("[Cache] 连接 Redis 失败 (%v)，平滑降级至高性能本地内存缓存引擎", err)
	} else {
		logrus.Info("[Cache] Redis 未启用，使用高性能本地内存缓存引擎")
	}
	return newMemoryCache()
}

// InitGlobalCache 初始化全局缓存（带平滑降级）
func InitGlobalCache(cfg Config) Cache {
	once.Do(func() {
		GlobalCache = NewCache(cfg)
	})
	return GlobalCache
}

// SetGlobalCacheForTest 供单元/集成测试重置缓存引擎
func SetGlobalCacheForTest(c Cache) {
	GlobalCache = c
}

// -------------------------------------------------------------
// Redis 缓存实现
// -------------------------------------------------------------

type redisCache struct {
	client *redis.Client
}

func newRedisCache(cfg Config) (*redisCache, error) {
	client := redis.NewClient(&redis.Options{
		Addr:         cfg.Addr,
		Password:     cfg.Password,
		DB:           cfg.DB,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, err
	}

	return &redisCache{client: client}, nil
}

func (r *redisCache) Get(ctx context.Context, key string) (string, error) {
	val, err := r.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNil
	}
	return val, err
}

// Take atomically reads and deletes a one-time value.
func (r *redisCache) Take(ctx context.Context, key string) (string, error) {
	val, err := r.client.GetDel(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNil
	}
	return val, err
}

func (r *redisCache) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) error {
	var valStr string
	switch v := value.(type) {
	case string:
		valStr = v
	case []byte:
		valStr = string(v)
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		valStr = string(data)
	}
	return r.client.Set(ctx, key, valStr, expiration).Err()
}

func (r *redisCache) Del(ctx context.Context, keys ...string) error {
	return r.client.Del(ctx, keys...).Err()
}

func (r *redisCache) Exists(ctx context.Context, keys ...string) (bool, error) {
	count, err := r.client.Exists(ctx, keys...).Result()
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *redisCache) Type() string {
	return "redis"
}

func (r *redisCache) LPush(ctx context.Context, key string, values ...interface{}) error {
	return r.client.LPush(ctx, key, values...).Err()
}

func (r *redisCache) RPop(ctx context.Context, key string) (string, error) {
	val, err := r.client.RPop(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNil
	}
	return val, err
}

func (r *redisCache) LLen(ctx context.Context, key string) (int64, error) {
	return r.client.LLen(ctx, key).Result()
}

// -------------------------------------------------------------
// Memory 本地内存缓存实现 (并发安全带过期回收)
// -------------------------------------------------------------

type memItem struct {
	val       string
	expiresAt time.Time
}

type memoryCache struct {
	mu     sync.RWMutex
	items  map[string]memItem
	queues map[string][]string
}

func newMemoryCache() *memoryCache {
	mc := &memoryCache{
		items:  make(map[string]memItem),
		queues: make(map[string][]string),
	}

	// 后台定期清理过期键
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			mc.mu.Lock()
			now := time.Now()
			for k, v := range mc.items {
				if !v.expiresAt.IsZero() && now.After(v.expiresAt) {
					delete(mc.items, k)
				}
			}
			mc.mu.Unlock()
		}
	}()

	return mc
}

func (m *memoryCache) Get(ctx context.Context, key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	item, ok := m.items[key]
	if !ok {
		return "", ErrNil
	}
	if !item.expiresAt.IsZero() && time.Now().After(item.expiresAt) {
		return "", ErrNil
	}
	return item.val, nil
}

func (m *memoryCache) Take(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[key]
	delete(m.items, key)
	if !ok || (!item.expiresAt.IsZero() && !time.Now().Before(item.expiresAt)) {
		return "", ErrNil
	}
	return item.val, nil
}

func (m *memoryCache) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) error {
	var valStr string
	switch v := value.(type) {
	case string:
		valStr = v
	case []byte:
		valStr = string(v)
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		valStr = string(data)
	}

	var exp time.Time
	if expiration > 0 {
		exp = time.Now().Add(expiration)
	}

	m.mu.Lock()
	m.items[key] = memItem{
		val:       valStr,
		expiresAt: exp,
	}
	m.mu.Unlock()
	return nil
}

func (m *memoryCache) Del(ctx context.Context, keys ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.items, k)
		delete(m.queues, k)
	}
	return nil
}

func (m *memoryCache) Exists(ctx context.Context, keys ...string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now()
	for _, k := range keys {
		if item, ok := m.items[k]; ok {
			if item.expiresAt.IsZero() || now.Before(item.expiresAt) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (m *memoryCache) Type() string {
	return "memory"
}

func (m *memoryCache) LPush(ctx context.Context, key string, values ...interface{}) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	q := m.queues[key]
	for _, v := range values {
		q = append([]string{fmt.Sprint(v)}, q...)
	}
	m.queues[key] = q
	return nil
}

func (m *memoryCache) RPop(ctx context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.queues[key]
	if !ok || len(q) == 0 {
		return "", ErrNil
	}
	lastIdx := len(q) - 1
	val := q[lastIdx]
	m.queues[key] = q[:lastIdx]
	return val, nil
}

func (m *memoryCache) LLen(ctx context.Context, key string) (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q := m.queues[key]
	return int64(len(q)), nil
}
