package resolver

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNSHosts(t *testing.T) {
	partial := errors.New("one server failed")
	hosts, err := nsHosts([]*net.NS{{Host: "a.ns."}, {Host: "b.ns."}}, partial)
	require.NoError(t, err, "records win over an error")
	assert.Equal(t, []string{"a.ns.", "b.ns."}, hosts)

	hosts, err = nsHosts(nil, partial)
	assert.ErrorIs(t, err, partial)
	assert.Nil(t, hosts)
}

func TestTrusted_CancelledWhileWaiting(t *testing.T) {
	d := newDNSStage(nil)
	d.canaries["com"] = &canary{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.False(t, d.trusted(ctx, "com"))
}

func TestLookupForSale_Off(t *testing.T) {
	info, err := (&ResolverService{}).lookupForSale(context.Background(), "x.com")
	assert.NoError(t, err)
	assert.Nil(t, info)
}

func TestStart_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var got error
	NewResolverService(config.NewTldxContext(), WithRDAPQuerier(rdapFound)).start(ctx, "x.com", func(_ Verdict, err error) { got = err })
	assert.ErrorIs(t, got, context.Canceled)
}

func newTestLane() *lane {
	return newLane("test", registry.Limits{Concurrency: 1, Burst: 1})
}

func TestLane_CancelledDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	l := newTestLane()
	l.retries = 3
	l.backoff = func(int) time.Duration {
		cancel()
		return time.Hour
	}
	abandoned := make(chan error, 1)
	l.submit(&task{
		ctx:     ctx,
		run:     func() reply { return reply{kind: replyFailed, err: errors.New("timeout")} },
		abandon: func(err error) { abandoned <- err },
	})
	select {
	case err := <-abandoned:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("the task waited out the backoff")
	}
}

func TestLane_DropCancelled(t *testing.T) {
	live, cancelled := context.Background(), canceledContext()
	var dropped []error
	l := newTestLane()
	l.queue = []*task{
		{ctx: cancelled, abandon: func(err error) { dropped = append(dropped, err) }},
		{ctx: live, abandon: func(error) { t.Error("a live task was dropped") }},
	}
	l.dropCancelled()
	assert.Len(t, l.queue, 1)
	require.Len(t, dropped, 1)
	assert.ErrorIs(t, dropped[0], context.Canceled)
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestVerifyStage_CloseStopsTheTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeRegistrar{}
		s := newVerifyStage(context.Background(), f, func(DomainResult) {}, nil)
		s.submit(DomainResult{Domain: "a.com", Available: true})
		s.close()
		time.Sleep(2 * verifyWait)
		synctest.Wait()
		assert.Empty(t, f.batches, "a closed stage sends nothing")
	})
}

func TestLane_CancelledBeforeItRuns(t *testing.T) {
	l := newTestLane()
	l.active = 1
	var got error
	l.exec(&task{
		ctx:     canceledContext(),
		run:     func() reply { t.Error("a cancelled task ran"); return reply{} },
		abandon: func(err error) { got = err },
	}, time.Now())
	assert.ErrorIs(t, got, context.Canceled)
	assert.Zero(t, l.active)
}

func TestClock(t *testing.T) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	assert.Equal(t, "12:00", clock(today))
	assert.Equal(t, "12:00 on "+today.AddDate(0, 0, 3).Format("2 Jan"), clock(today.AddDate(0, 0, 3)))
}
