package syncinfra

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
)

// Fanout runs independent units of work with bounded concurrency: at most
// Max in flight at once, and at most PerKey of them sharing one key (a site,
// an account). One slow or failing key then queues behind its own cap
// instead of taking every slot, and the others keep flowing — a submission
// fanned out to N sites, or the pages of one site's resync, each get the
// concurrency their target can take.
//
// It is the one implementation of the shape that used to be hand-rolled per
// call site (a channel semaphore for the whole, a second one per site, a
// WaitGroup): the acquire order is the same for every caller — the overall
// slot first, then the key's — so two callers can never wait on each other.
//
// Go dispatches: it returns once the unit is running or queued behind its
// caps, so at most Max worker goroutines exist however many units are
// handed in. Wait returns when every dispatched unit has finished. A unit
// that panics is recovered (see OnPanic): the worker shares the API's
// process, and one bad row must not take the service down.
type Fanout[K comparable] struct {
	total  chan struct{}
	perKey int

	mu   sync.Mutex
	keys map[K]chan struct{}
	wg   sync.WaitGroup

	// OnPanic replaces the default recover-and-log of a unit that panicked;
	// name tells the unit's key. nil = log the panic with its stack.
	OnPanic func(name string)
}

// NewFanout answers a fan-out allowing max units at once, perKey of them per
// key. A value below 1 (or a perKey above max) is clamped: there is always
// room for one unit.
func NewFanout[K comparable](max, perKey int) *Fanout[K] {
	if max < 1 {
		max = 1
	}
	if perKey < 1 || perKey > max {
		perKey = max
	}
	return &Fanout[K]{total: make(chan struct{}, max), perKey: perKey, keys: map[K]chan struct{}{}}
}

// slot is the key's own gate, made on first use. The map of gates is written
// under the lock only; a gate, once made, is used through its channel.
func (f *Fanout[K]) slot(key K) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, ok := f.keys[key]
	if !ok {
		ch = make(chan struct{}, f.perKey)
		f.keys[key] = ch
	}
	return ch
}

// Go runs fn as one unit of key. It blocks until the unit holds both its
// slots, then returns and fn runs on its own goroutine; false (and fn never
// runs) when ctx ended first. A false ends the caller's dispatch loop: what
// is already running still finishes, and Wait covers it.
func (f *Fanout[K]) Go(ctx context.Context, key K, fn func()) bool {
	select {
	case f.total <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	gate := f.slot(key)
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		<-f.total
		return false
	}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		// Released in the reverse order of the acquire: the key's, then the overall.
		defer func() { <-gate }()
		defer func() { <-f.total }()
		defer f.guard(key)
		fn()
	}()
	return true
}

// Wait blocks until every unit Go dispatched has finished.
func (f *Fanout[K]) Wait() { f.wg.Wait() }

// guard is the unit's recover: a panic is contained to the unit — the loop
// it belongs to, and the service, go on.
func (f *Fanout[K]) guard(key K) {
	if r := recover(); r != nil {
		if f.OnPanic != nil {
			f.OnPanic(fmt.Sprintf("fanout:%v", key))
			return
		}
		log.Printf("PANIC fanout unit %v: %v\n%s", key, r, debug.Stack())
	}
}
