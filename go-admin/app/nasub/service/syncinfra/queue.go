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

// An id names the subject and the slice of time its ask fell in: asks for the
// same pool or channel inside one slice coalesce into one task, and the next
// slice gets a fresh id.
//
// The ids used to be fixed per subject ("poolsync:7", "billcheck:42"), so a
// subject had at most one task of its kind at a time. Asynq keeps a task's id
// for as long as it keeps the task — 90 days for an archived one — so a sync
// round that timed out three times (parked on its pool's lock behind a long
// resync) took its pool's id away for 90 days: every later ask for a refresh
// round was refused as a duplicate, the refusal being silent by design, and
// the pool synced no more. Ten seconds is longer than two asks for the same
// read can be apart by accident, and a tombstone now costs one beat at most.
// A second task racing a chain is safe by construction — a bill check that
// arrives before its row is due reads nothing, and the pool's lock serializes
// the rest.
const idSlice = 10 * time.Second

// taskIDSlice is the slice of time now falls in.
func taskIDSlice(now time.Time) int64 { return now.UnixNano() / int64(idSlice) }

// poolSyncID is the task id of the sync round asked for poolID at now.
func poolSyncID(poolID int64, now time.Time) string {
	return fmt.Sprintf("poolsync:%d:%d", poolID, taskIDSlice(now))
}

// billCheckID is the task id of the bill check asked for a channel at now.
func billCheckID(p BillCheckPayload, now time.Time) string {
	return fmt.Sprintf("billcheck:%d:%d", p.ChannelID, taskIDSlice(now))
}

// EnqueueBillCheck schedules a bill-check task on the high-priority queue after
// delay: whoever asks for a channel's check inside one slice — the
// registration, the regular round, the startup seeding — lands on one task.
func (q *Queue) EnqueueBillCheck(ctx context.Context, p BillCheckPayload, delay time.Duration) error {
	return q.enqueueBillCheck(ctx, p, delay, billCheckID(p, time.Now()))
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

// BillCheckRequeueID is the task id of a bill check's follow-up due at fire:
// named by the moment it is due — "at" tells it apart from a slice id, the
// two being numbers of different magnitudes — so two paths asking for the
// same read at the same moment land on one task.
func BillCheckRequeueID(p BillCheckPayload, fire time.Time) string {
	return fmt.Sprintf("billcheck:%d:at%d", p.ChannelID, fire.Unix())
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
		asynq.TaskID(poolSyncID(poolID, time.Now())),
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
	// redisDown is set while a Redis write is failing, so the failure is
	// logged once per outage (see redisErr).
	redisDown bool
}

// redisErr notes how a Redis write went. Memory is what the process reads;
// Redis holds only the copy a restart resumes from, so a failed write costs
// nothing until then — worth one line when it starts (a restart would resume
// from the last stored copy: an older tail, a pass nobody needed), not one
// per round, and one when it ends. Called with s.mu not held.
func (s *CursorStore) redisErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err == nil && s.redisDown:
		s.redisDown = false
		log.Print("nasub cursor store: Redis writes are back")
	case err != nil && !s.redisDown:
		s.redisDown = true
		log.Printf("nasub cursor store: Redis write failed, cursors stay in memory meanwhile (a restart resumes from the last stored copy): %v", err)
	}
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
			s.redisErr(s.rdb.Set(ctx, cursorKey(poolID), raw, 7*24*time.Hour).Err())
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
		_, err := pipe.Exec(ctx)
		s.redisErr(err)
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
			s.redisErr(s.rdb.Del(ctx, key).Err())
			return
		}
		if raw, err := json.Marshal(ids); err == nil {
			s.redisErr(s.rdb.Set(ctx, key, raw, 24*time.Hour).Err())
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
