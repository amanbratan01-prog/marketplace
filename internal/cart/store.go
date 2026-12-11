package cart

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Store keeps carts. The Redis implementation stores each cart as a hash:
// key "cart:<userID>", field = product id, value = quantity.
type Store interface {
	Set(ctx context.Context, userID, productID string, quantity int) error
	Remove(ctx context.Context, userID, productID string) error
	Get(ctx context.Context, userID string) ([]Item, error)
	Clear(ctx context.Context, userID string) error
}

type RedisStore struct {
	rdb *redis.Client
	ttl time.Duration
}

func NewRedisStore(rdb *redis.Client, ttl time.Duration) *RedisStore {
	return &RedisStore{rdb: rdb, ttl: ttl}
}

func cartKey(userID string) string { return "cart:" + userID }

func (s *RedisStore) Set(ctx context.Context, userID, productID string, quantity int) error {
	key := cartKey(userID)

	pipe := s.rdb.TxPipeline()
	pipe.HSet(ctx, key, productID, quantity)
	pipe.Expire(ctx, key, s.ttl) // an abandoned cart disappears by itself
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("cart set: %w", err)
	}
	return nil
}

func (s *RedisStore) Remove(ctx context.Context, userID, productID string) error {
	if err := s.rdb.HDel(ctx, cartKey(userID), productID).Err(); err != nil {
		return fmt.Errorf("cart remove: %w", err)
	}
	return nil
}

func (s *RedisStore) Get(ctx context.Context, userID string) ([]Item, error) {
	m, err := s.rdb.HGetAll(ctx, cartKey(userID)).Result()
	if err != nil {
		return nil, fmt.Errorf("cart get: %w", err)
	}

	items := make([]Item, 0, len(m))
	for productID, raw := range m {
		qty, err := strconv.Atoi(raw)
		if err != nil || qty < 1 {
			continue // ignore corrupted entries
		}
		items = append(items, Item{ProductID: productID, Quantity: qty})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ProductID < items[j].ProductID })
	return items, nil
}

func (s *RedisStore) Clear(ctx context.Context, userID string) error {
	if err := s.rdb.Del(ctx, cartKey(userID)).Err(); err != nil {
		return fmt.Errorf("cart clear: %w", err)
	}
	return nil
}
