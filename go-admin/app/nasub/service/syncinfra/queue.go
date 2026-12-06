package syncinfra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// Priority queue names for Asynq. Weights enforce strict precedence:
// writes/renewals > disabled bill checks > channel sync > board/site health.
const (
	QueueCritical = "critical"
	QueueHigh     = "high"
	QueueDefault  = "default"
	QueueLow      = "low"
)

// Task type identifiers dispatched through Asynq.
const (
	TaskBillCheck = "nasub:bill_check"
	TaskPoolSync  = "nasub:pool_sync"
)

// BillCheckPayload identifies one disabled channel whose bill is being watched.
type BillCheckPayload struct {
	PoolID    int64 `json:"pool_id"`
	ChannelID int   `json:"channel_id"`
	NewAPIID  int   `json:"newapi_id"`
}

// PoolSyncPayload triggers one sync round for a specific pool.
type PoolSyncPayload struct {
	PoolID int64 `json:"pool_id"`
}

// RedisConfig captures Redis connection settings for syncinfra.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

// Queue wraps an Asynq client + Redis client for enqueuing tasks and persisting
// per-pool sync cursors, in-flight seen sets, and backlogs across restarts.
type Queue struct {
	cfg    RedisConfig
	rdb    *redis.Client
	client *asynq.Client
}

// OpenQueue connects to Redis and verifies reachability with a short ping.
// Returns nil, nil when Addr is empty (local-only mode).
func OpenQueue(ctx context.Context, cfg RedisConfig) (*Queue, error) {
	if cfg.Addr == "" {
		return nil, nil
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:         cfg.Addr,
		Password:     cfg.Password,
		DB:           cfg.DB,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	})
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := rdb.Ping(pctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis ping %s: %w", cfg.Addr, err)
	}
	client := asynq.NewClient(asynq.RedisClientOpt{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
	return &Queue{cfg: cfg, rdb: rdb, client: client}, nil
}

// Redis returns the underlying go-redis client (nil if unopened).
func (q *Queue) Redis() *redis.Client {
	if q == nil {
		return nil
	}
	return q.rdb
}

// RedisOpt returns asynq.RedisClientOpt for constructing an asynq.Server.
func (q *Queue) RedisOpt() asynq.RedisClientOpt {
	return asynq.RedisClientOpt{
		Addr:     q.cfg.Addr,
		Password: q.cfg.Password,
		DB:       q.cfg.DB,
	}
}

// EnqueueBillCheck schedules a bill-check task on the high-priority queue after
// delay. The task id deduplicates pending/active checks per channel: whoever
// asks for a channel's check — the registration, the regular round, the
// startup seeding — it has at most one task of this kind at a time.
func (q *Queue) EnqueueBillCheck(ctx context.Context, p BillCheckPayload, delay time.Duration) error {
	return q.enqueueBillCheck(ctx, p, delay, fmt.Sprintf("billcheck:%d", p.ChannelID))
}

// RequeueBillCheck schedules the follow-up of a running bill check — the
// Asynq handler's own next read — for fire. Its id carries that moment
// (BillCheckRequeueID), for two reasons. The running task's id stays held in
// Redis until its handler returns, so a follow-up under that same id was
// refused as a duplicate and — the refusal being silent by design — every
// chain ended after its first read. And every path asking for the same read
// at the same moment (the chain itself, a second chain, a task racing it)
// lands on the one task instead of piling up.
func (q *Queue) RequeueBillCheck(ctx context.Context, p BillCheckPayload, fire time.Time) error {
	if fire.IsZero() {
		fire = time.Now()
	}
	return q.enqueueBillCheck(ctx, p, time.Until(fire), BillCheckRequeueID(p, fire))
}

// BillCheckRequeueID is the task id of a bill check's follow-up due at fire.
// It never equals the channel's own id (EnqueueBillCheck), which the running
// task still holds.
func BillCheckRequeueID(p BillCheckPayload, fire time.Time) string {
	return fmt.Sprintf("billcheck:%d:%d", p.ChannelID, fire.Unix())
}

func (q *Queue) enqueueBillCheck(ctx context.Context, p BillCheckPayload, delay time.Duration, taskID string) error {
	if q == nil || q.client == nil || p.ChannelID <= 0 || p.PoolID <= 0 {
		return nil
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if delay < 0 {
		delay = 0
	}
	opts := []asynq.Option{
		asynq.Queue(QueueHigh),
		asynq.ProcessIn(delay),
		asynq.TaskID(taskID),
		asynq.MaxRetry(5),
		asynq.Timeout(30 * time.Second),
	}
	_, err = q.client.EnqueueContext(ctx, asynq.NewTask(TaskBillCheck, body), opts...)
	if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

// EnqueuePoolSync schedules one sync round for poolID on the default queue.
// Uses TaskID (released as soon as the task finishes, unlike Unique TTL which
// blocked fast follow-up passes for 30s).
func (q *Queue) EnqueuePoolSync(ctx context.Context, poolID int64, delay time.Duration) error {
	if q == nil || q.client == nil || poolID <= 0 {
		return nil
	}
	body, err := json.Marshal(PoolSyncPayload{PoolID: poolID})
	if err != nil {
		return err
	}
	if delay < 0 {
		delay = 0
	}
	opts := []asynq.Option{
		asynq.Queue(QueueDefault),
		asynq.ProcessIn(delay),
		asynq.TaskID(fmt.Sprintf("poolsync:%d", poolID)),
		asynq.MaxRetry(2),
		asynq.Timeout(5 * time.Minute),
	}
	_, err = q.client.EnqueueContext(ctx, asynq.NewTask(TaskPoolSync, body), opts...)
	if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

// NewServer constructs an Asynq worker server with the four priority queues.
func (q *Queue) NewServer(concurrency int) *asynq.Server {
	if concurrency < 4 {
		concurrency = 4
	}
	return asynq.NewServer(q.RedisOpt(), asynq.Config{
		Concurrency: concurrency,
		Queues: map[string]int{
			QueueCritical: 6,
			QueueHigh:     4,
			QueueDefault:  2,
			QueueLow:      1,
		},
		StrictPriority: false,
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			log.Printf("asynq task %s failed: %v", task.Type(), err)
		}),
	})
}

// PoolCursor is the resumable per-pool sync progress stored in Redis (or memory
// fallback) so restarts and failovers resume cleanly without rescanning from
// scratch.
type PoolCursor struct {
	Finger      string `json:"finger"`
	TailLow     int64  `json:"tail_low"`
	TailTop     int64  `json:"tail_top"`
	RealtimeAt  int64  `json:"realtime_at"`
	AuditAt     int64  `json:"audit_at"`
	LastFull    int64  `json:"last_full"`
	PassPage    int    `json:"pass_page"`
	PassStarted int64  `json:"pass_started"`
	DirtyAgain  bool   `json:"dirty_again"`
}

// CursorStore persists PoolCursor, in-flight pass.seen sets, and unread
// backlogs per pool so restarts never trigger false-absence storms or drop
// pending point reads.
type CursorStore struct {
	rdb     *redis.Client
	mu      sync.Mutex
	mem     map[int64]PoolCursor
	seen    map[int64]map[int]bool
	backlog map[int64][]int
}

// NewCursorStore creates a Redis-backed (or in-memory if rdb == nil) store.
func NewCursorStore(rdb *redis.Client) *CursorStore {
	return &CursorStore{
		rdb:     rdb,
		mem:     map[int64]PoolCursor{},
		seen:    map[int64]map[int]bool{},
		backlog: map[int64][]int{},
	}
}

func cursorKey(poolID int64) string   { return "nasub:sync:cursor:" + strconv.FormatInt(poolID, 10) }
func passSeenKey(poolID int64) string { return "nasub:sync:pass_seen:" + strconv.FormatInt(poolID, 10) }
func backlogKey(poolID int64) string  { return "nasub:sync:backlog:" + strconv.FormatInt(poolID, 10) }

// Load retrieves the stored cursor for poolID; ok=false if none exists.
func (s *CursorStore) Load(ctx context.Context, poolID int64) (PoolCursor, bool) {
	if s == nil {
		return PoolCursor{}, false
	}
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, cursorKey(poolID)).Bytes()
		if err == nil && len(raw) > 0 {
			var c PoolCursor
			if json.Unmarshal(raw, &c) == nil {
				return c, true
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.mem[poolID]
	return c, ok
}

// Save persists the cursor for poolID (TTL 7 days in Redis).
func (s *CursorStore) Save(ctx context.Context, poolID int64, c PoolCursor) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.mem[poolID] = c
	s.mu.Unlock()
	if s.rdb != nil {
		if raw, err := json.Marshal(c); err == nil {
			_ = s.rdb.Set(ctx, cursorKey(poolID), raw, 7*24*time.Hour).Err()
		}
	}
}

// AddPassSeen appends seen new-api channel IDs to the in-flight pass set in
// Redis (and memory fallback), preventing false-absence storms after a restart.
func (s *CursorStore) AddPassSeen(ctx context.Context, poolID int64, ids []int) {
	if s == nil || len(ids) == 0 {
		return
	}
	s.mu.Lock()
	if s.seen[poolID] == nil {
		s.seen[poolID] = map[int]bool{}
	}
	for _, id := range ids {
		s.seen[poolID][id] = true
	}
	s.mu.Unlock()
	if s.rdb != nil {
		key := passSeenKey(poolID)
		members := make([]any, len(ids))
		for i, id := range ids {
			members[i] = id
		}
		pipe := s.rdb.Pipeline()
		pipe.SAdd(ctx, key, members...)
		pipe.Expire(ctx, key, 24*time.Hour)
		_, _ = pipe.Exec(ctx)
	}
}

// LoadPassSeen restores the seen IDs of an interrupted full pass.
func (s *CursorStore) LoadPassSeen(ctx context.Context, poolID int64) (map[int]bool, bool) {
	if s == nil {
		return nil, false
	}
	if s.rdb != nil {
		raw, err := s.rdb.SMembers(ctx, passSeenKey(poolID)).Result()
		if err == nil && len(raw) > 0 {
			out := make(map[int]bool, len(raw))
			for _, item := range raw {
				if id, perr := strconv.Atoi(item); perr == nil {
					out[id] = true
				}
			}
			return out, true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.seen[poolID]; len(m) > 0 {
		out := make(map[int]bool, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out, true
	}
	return nil, false
}

// ClearPassSeen drops the pass_seen set when a full pass completes or starts fresh.
func (s *CursorStore) ClearPassSeen(ctx context.Context, poolID int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.seen, poolID)
	s.mu.Unlock()
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, passSeenKey(poolID)).Err()
	}
}

// SaveBacklog persists the pool's remaining unread backlog IDs across restarts.
func (s *CursorStore) SaveBacklog(ctx context.Context, poolID int64, ids []int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if len(ids) == 0 {
		delete(s.backlog, poolID)
	} else {
		cp := make([]int, len(ids))
		copy(cp, ids)
		s.backlog[poolID] = cp
	}
	s.mu.Unlock()
	if s.rdb != nil {
		key := backlogKey(poolID)
		if len(ids) == 0 {
			_ = s.rdb.Del(ctx, key).Err()
			return
		}
		if raw, err := json.Marshal(ids); err == nil {
			_ = s.rdb.Set(ctx, key, raw, 24*time.Hour).Err()
		}
	}
}

// LoadBacklog restores any unfinished backlog IDs persisted before a restart.
func (s *CursorStore) LoadBacklog(ctx context.Context, poolID int64) []int {
	if s == nil {
		return nil
	}
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, backlogKey(poolID)).Bytes()
		if err == nil && len(raw) > 0 {
			var ids []int
			if json.Unmarshal(raw, &ids) == nil {
				return ids
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ids := s.backlog[poolID]; len(ids) > 0 {
		cp := make([]int, len(ids))
		copy(cp, ids)
		return cp
	}
	return nil
}
