package resolver

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/brandonyoungdev/tldx/internal/registry"
)

const (
	stallBudget = 30 * time.Second
	maxFailures = 8

	minPause        = time.Second
	maxPause        = 8 * time.Second
	minSlowInterval = 250 * time.Millisecond
	maxSlowInterval = 5 * time.Second
	speedUpAfter    = 5
	downFor         = time.Minute
	guessedBlock    = 15 * time.Minute
	noticeAfter     = 10 * time.Second
)

type reply struct {
	kind       replyKind
	err        error
	retryAfter time.Duration
}

type replyKind int

const (
	replyAnswered replyKind = iota
	replyLimited
	replyFailed
	replyRefused
)

type task struct {
	ctx     context.Context
	run     func() reply
	abandon func(error)
	tries   int
}

type lane struct {
	name    string
	retries int
	backoff func(try int) time.Duration
	notice  func(string)
	blocked func(registry.Block)

	mu       sync.Mutex
	queue    []*task
	active   int
	timer    *time.Timer
	timerAt  time.Time
	down     error
	downEnds time.Time
	failures int
	streak   int
	noticed  bool

	maxActive, limit       int
	baseInterval, interval time.Duration
	burst, tokens          float64
	tokensAt               time.Time

	pause        time.Duration
	pausedUntil  time.Time
	limitedAt    time.Time
	limitedSince time.Time
}

func newLane(name string, limits registry.Limits) *lane {
	return &lane{
		name:         name,
		maxActive:    max(limits.Concurrency, 1),
		limit:        max(limits.Concurrency, 1),
		baseInterval: limits.Interval,
		interval:     limits.Interval,
		burst:        float64(max(limits.Burst, 1)),
		tokens:       float64(max(limits.Burst, 1)),
		tokensAt:     time.Now(),
	}
}

func (l *lane) currentlyDown() error {
	if l.down != nil && time.Now().After(l.downEnds) {
		l.down, l.failures, l.limitedSince = nil, 0, time.Time{}
	}
	return l.down
}

func (l *lane) submit(t *task) { l.enqueue(t, false) }

func (l *lane) enqueue(t *task, front bool) {
	l.mu.Lock()
	err := t.ctx.Err()
	if err == nil {
		err = l.currentlyDown()
	}
	if err != nil {
		l.mu.Unlock()
		t.abandon(err)
		return
	}
	if front {
		l.queue = append([]*task{t}, l.queue...)
	} else {
		l.queue = append(l.queue, t)
	}
	l.pump()
	l.mu.Unlock()
}

// pump must be called with l.mu held.
func (l *lane) pump() {
	for len(l.queue) > 0 && l.active < l.limit {
		now := time.Now()
		if wait := l.wait(now); wait > 0 {
			l.wakeIn(now, wait)
			return
		}
		t := l.queue[0]
		l.queue[0] = nil
		l.queue = l.queue[1:]
		l.tokens--
		l.active++
		go l.exec(t, now)
	}
}

func (l *lane) wait(now time.Time) time.Duration {
	if d := l.pausedUntil.Sub(now); d > 0 {
		return d
	}
	if l.interval <= 0 {
		l.tokens = max(l.tokens, 1)
		return 0
	}
	l.tokens = min(l.burst, l.tokens+float64(now.Sub(l.tokensAt))/float64(l.interval))
	l.tokensAt = now
	if l.tokens >= 1 {
		return 0
	}
	// Rounded up so the timer never fires early.
	return time.Duration((1-l.tokens)*float64(l.interval)) + time.Microsecond
}

func (l *lane) wakeIn(now time.Time, d time.Duration) {
	at := now.Add(d)
	if l.timer != nil && !l.timerAt.After(at) && l.timerAt.After(now) {
		return
	}
	if l.timer != nil {
		l.timer.Stop()
	}
	l.timerAt = at
	l.timer = time.AfterFunc(d, func() {
		l.mu.Lock()
		l.pump()
		l.mu.Unlock()
	})
	l.mentionWait()
}

func (l *lane) mentionWait() {
	left := time.Duration(len(l.queue)) * l.interval
	if l.noticed || l.notice == nil || left < noticeAfter {
		return
	}
	l.noticed = true
	go l.notice(fmt.Sprintf("%s limits how fast it can be queried: %d names waiting, about %s",
		l.name, len(l.queue), left.Round(time.Second)))
}

func (l *lane) exec(t *task, started time.Time) {
	if err := t.ctx.Err(); err != nil {
		l.release(func() {})
		t.abandon(err)
		return
	}

	switch r := t.run(); r.kind {
	case replyAnswered:
		l.release(l.answered)

	case replyLimited:
		var dropped []*task
		l.release(func() { dropped = l.slowDown(started, r.retryAfter) })
		abandonAll(dropped, l.reason())
		l.enqueue(t, true)

	case replyFailed, replyRefused:
		if err := t.ctx.Err(); err != nil {
			l.release(func() {})
			t.abandon(err)
			return
		}
		var dropped []*task
		l.release(func() { dropped = l.failed() })
		abandonAll(dropped, l.reason())

		if r.kind == replyRefused || t.tries >= l.retries {
			t.abandon(r.err)
			return
		}
		t.tries++
		select {
		case <-time.After(l.backoff(t.tries)):
			l.enqueue(t, true)
		case <-t.ctx.Done():
			t.abandon(t.ctx.Err())
		}
	}
}

func (l *lane) release(update func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	update()
	l.pump()
}

func (l *lane) answered() {
	l.limitedSince = time.Time{}
	l.failures = 0
	if l.streak++; l.streak < speedUpAfter {
		return
	}
	l.streak = 0
	l.pause = 0
	l.limit = min(l.limit+1, l.maxActive)
	if l.interval = l.interval * 4 / 5; l.interval < max(l.baseInterval, 20*time.Millisecond) {
		l.interval = l.baseInterval
	}
}

func (l *lane) slowDown(started time.Time, retryAfter time.Duration) []*task {
	now := time.Now()
	if l.limitedSince.IsZero() {
		l.limitedSince = now
	}
	if retryAfter > stallBudget {
		return l.giveUpBlocked(registry.Block{Until: now.Add(retryAfter), Stated: true})
	}
	if now.Sub(l.limitedSince) > stallBudget {
		return l.giveUpBlocked(registry.Block{Until: now.Add(guessedBlock)})
	}
	if !started.After(l.limitedAt) && !l.limitedAt.IsZero() {
		return nil
	}

	l.limitedAt = now
	l.streak = 0
	l.pause = min(max(l.pause*2, minPause), maxPause)
	l.pausedUntil = now.Add(max(retryAfter, l.pause))
	l.limit = max(l.limit/2, 1)
	l.interval = min(max(l.interval*3/2, minSlowInterval), maxSlowInterval)
	l.tokens, l.tokensAt = 1, l.pausedUntil
	l.burst = 1
	return nil
}

func (l *lane) failed() []*task {
	l.streak = 0
	if l.failures++; l.failures >= maxFailures {
		return l.giveUp(&serverError{}, time.Now().Add(downFor))
	}
	return nil
}

func (l *lane) giveUpBlocked(b registry.Block) []*task {
	if l.blocked != nil && l.down == nil {
		l.blocked(b)
	}
	return l.giveUp(&serverError{block: &b}, b.Until)
}

func (l *lane) giveUp(err error, until time.Time) []*task {
	if l.down == nil {
		l.down, l.downEnds = err, until
	}
	dropped := l.queue
	l.queue = nil
	return dropped
}

func (l *lane) reason() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.down
}

func (l *lane) dropCancelled() {
	l.mu.Lock()
	var kept, dropped []*task
	for _, t := range l.queue {
		if t.ctx.Err() != nil {
			dropped = append(dropped, t)
		} else {
			kept = append(kept, t)
		}
	}
	l.queue = kept
	l.mu.Unlock()

	for _, t := range dropped {
		t.abandon(t.ctx.Err())
	}
}

func abandonAll(tasks []*task, err error) {
	for _, t := range tasks {
		t.abandon(err)
	}
}

type Queues struct {
	mu  sync.Mutex
	all map[string]*lane
}

func NewQueues() *Queues { return &Queues{all: make(map[string]*lane)} }

func (ls *Queues) get(service Source, host string, create func(Source, string) *lane) *lane {
	key := string(service) + " " + host
	ls.mu.Lock()
	defer ls.mu.Unlock()
	l, ok := ls.all[key]
	if !ok {
		l = create(service, host)
		ls.all[key] = l
	}
	return l
}

func (ls *Queues) dropCancelled() {
	ls.mu.Lock()
	all := make([]*lane, 0, len(ls.all))
	for _, l := range ls.all {
		all = append(all, l)
	}
	ls.mu.Unlock()
	for _, l := range all {
		l.dropCancelled()
	}
}
