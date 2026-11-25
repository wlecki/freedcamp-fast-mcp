package freedcamp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Run with -race: wait must not read blocked outside the lock while block
// keeps moving it.
func TestLimiterBlockWhileWaitingNoRace(t *testing.T) {
	l := &limiter{interval: time.Millisecond, now: time.Now}
	l.block(time.Now().Add(time.Hour))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			l.block(time.Now().Add(time.Hour + time.Duration(i)*time.Millisecond))
		}
	}()
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if e := rateLimited(l.wait(context.Background())); e == nil {
					t.Error("wait went through during a block")
					return
				}
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(stop)
	wg.Wait()
}

// Callers that give up must not leave their slots behind as dead time.
func TestLimiterCancelledWaitersFreeTheirSlots(t *testing.T) {
	const interval = 50 * time.Millisecond
	l := &limiter{interval: interval, now: time.Now}
	if err := l.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.wait(ctx) }()
	}
	time.Sleep(10 * time.Millisecond)
	cancel()
	wg.Wait()

	start := time.Now()
	if err := l.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	// One interval at most, not 20 cancelled slots (about 1 s).
	if d := time.Since(start); d > 2*interval {
		t.Fatalf("fresh call waited %v after the queue was cancelled", d)
	}
}

// A block that starts while callers are queued fails them at once, instead
// of when their turn comes.
func TestLimiterBlockFailsQueuedWaitersAtOnce(t *testing.T) {
	l := &limiter{interval: time.Hour, now: time.Now}
	if err := l.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 3)
	for i := 0; i < 3; i++ {
		go func() { errs <- l.wait(context.Background()) }()
	}
	time.Sleep(10 * time.Millisecond)
	l.block(time.Now().Add(time.Minute))
	timeout := time.After(time.Second)
	for i := 0; i < 3; i++ {
		select {
		case err := <-errs:
			if rateLimited(err) == nil {
				t.Fatalf("err = %v, want rate limited", err)
			}
		case <-timeout:
			t.Fatal("queued callers still waiting after the block started")
		}
	}
}

// A caller that already gave up gets its error and doesn't use up a slot.
func TestLimiterCancelledCallerTakesNoSlot(t *testing.T) {
	l := &limiter{interval: time.Hour, now: time.Now}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 50; i++ {
		if err := l.wait(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	}
	if !l.next.IsZero() {
		t.Fatalf("a cancelled caller took a slot, next = %v", l.next)
	}
}

// Queued callers go one at a time, in order.
func TestLimiterQueueIsFIFO(t *testing.T) {
	l := &limiter{interval: 20 * time.Millisecond, now: time.Now}
	l.pause(time.Now().Add(time.Hour))
	order := make(chan int, 5)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.wait(context.Background())
			order <- i
		}()
		// Wait until it is in the queue, so they join in order.
		for queued := 0; queued != i+1; {
			time.Sleep(time.Millisecond)
			l.mu.Lock()
			queued = len(l.queue)
			l.mu.Unlock()
		}
	}
	// End the pause: block and pause only move forward, so reset it here.
	l.mu.Lock()
	l.until = time.Time{}
	l.wake()
	l.mu.Unlock()
	wg.Wait()
	close(order)
	want := 0
	for got := range order {
		if got != want {
			t.Fatalf("caller %d went at position %d", got, want)
		}
		want++
	}
}

// Parallel calls during a rate limit share one round of retries: the 429s
// count toward the block whoever sent them, so the total stays near one
// call's worth (1 + 2 retries) and they all fail after about one backoff
// cycle.
func TestLimiterParallel429SharesOneBackoff(t *testing.T) {
	backoff := []time.Duration{50 * time.Millisecond, 150 * time.Millisecond}
	for _, callers := range []int{1, 4, 8} {
		t.Run(fmt.Sprint(callers), func(t *testing.T) {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				w.WriteHeader(429)
				w.Write([]byte(tooMany))
			}))
			defer srv.Close()
			c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, MinInterval: 10 * time.Millisecond, Backoff: backoff})
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			var wg sync.WaitGroup
			for i := 0; i < callers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := c.Task(context.Background(), "1"); rateLimited(err) == nil {
						t.Errorf("err = %v, want rate limited", err)
					}
				}()
			}
			wg.Wait()
			d := time.Since(start)
			t.Logf("%d callers: %d requests, %v", callers, n.Load(), d)
			// 3 is one call's worth. Allow one more for a request sent
			// just before the first 429 came back.
			if got := n.Load(); got > 4 {
				t.Errorf("requests = %d, want at most 4", got)
			}
			// One backoff cycle is 200 ms.
			if d > 350*time.Millisecond {
				t.Errorf("took %v to fail, want about one backoff cycle", d)
			}
		})
	}
}

// Any other response resets the shared 429 count, so a later call gets the
// full retries again.
func TestLimiter429CountResetsAfterOtherResponse(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 429, 429, 200, then again.
		if n.Add(1)%3 != 0 {
			w.WriteHeader(429)
			w.Write([]byte(tooMany))
			return
		}
		w.Write([]byte(`{"http_code":200,"msg":"","data":{}}`))
	}))
	defer srv.Close()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, MinInterval: time.Millisecond, Backoff: []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := c.get(context.Background(), "tasks", nil); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if got := n.Load(); got != 6 {
		t.Fatalf("requests = %d, want 6", got)
	}
}

// A request that keeps getting 429 still gives up after its own retries,
// even when another caller's successes keep resetting the shared count.
func TestLimiter429BoundedWhenOthersSucceed(t *testing.T) {
	var limited atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "tasks/1") {
			limited.Add(1)
			w.WriteHeader(429)
			w.Write([]byte(tooMany))
			return
		}
		w.Write([]byte(`{"http_code":200,"msg":"","data":{}}`))
	}))
	defer srv.Close()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, MinInterval: 10 * time.Millisecond, Backoff: []time.Duration{50 * time.Millisecond, 150 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := c.get(ctx, "projects", nil); err != nil {
				return // blocked once the other call gives up
			}
		}
	}()
	start := time.Now()
	_, err = c.get(ctx, "tasks/1", nil)
	d := time.Since(start)
	close(stop)
	wg.Wait()
	t.Logf("limited call: %d requests, %v, err %v", limited.Load(), d, err)
	if rateLimited(err) == nil {
		t.Fatalf("err = %v, want rate limited", err)
	}
	if n := limited.Load(); n != 3 {
		t.Fatalf("limited call sent %d requests, want 3 (1 + 2 retries)", n)
	}
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// 429s from an old burst don't count against a call much later.
func TestLimiterOld429sExpire(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1700000000, 0)}
	var n atomic.Int32
	var fail atomic.Int32 // how many more 429s to send
	fail.Store(1 << 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if fail.Add(-1) >= 0 {
			w.WriteHeader(429)
			w.Write([]byte(tooMany))
			return
		}
		w.Write([]byte(`{"http_code":200,"msg":"","data":{}}`))
	}))
	defer srv.Close()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, Now: clock.now, MinInterval: time.Millisecond, Backoff: []time.Duration{time.Millisecond, time.Hour}})
	if err != nil {
		t.Fatal(err)
	}

	// Two 429s, then the call gives up during the hour-long backoff.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := c.get(ctx, "tasks", nil); done <- err }()
	for strikes := 0; strikes < 2; {
		time.Sleep(time.Millisecond)
		c.lim.mu.Lock()
		strikes = c.lim.strikes
		c.lim.mu.Unlock()
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("first call: %v", err)
	}

	// Much later the server sends one more 429 and then recovers.
	clock.add(3 * time.Hour)
	n.Store(0)
	fail.Store(1)
	_, err = c.get(context.Background(), "tasks", nil)
	t.Logf("later call: %d requests, err %v", n.Load(), err)
	if err != nil {
		t.Fatalf("later call: %v, want success after one retry", err)
	}
	if n.Load() != 2 {
		t.Fatalf("requests = %d, want 2", n.Load())
	}
}

// A 429 for a request sent before a block doesn't count against the first
// call after the block.
func TestLimiter429DuringBlockNotCounted(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1700000000, 0)}
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(429)
		w.Write([]byte(tooMany))
	}))
	defer srv.Close()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, Now: clock.now, MinInterval: time.Millisecond, Backoff: []time.Duration{time.Millisecond, time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	c.lim.strikeTTL = time.Hour // longer than the block, so only the block check matters
	c.lim.block(clock.now().Add(time.Minute))
	c.lim.limited() // the in-flight request's 429, as do() counts it
	clock.add(2 * time.Minute)
	_, err = c.get(context.Background(), "tasks", nil)
	t.Logf("call after the block: %d requests, err %v", n.Load(), err)
	if rateLimited(err) == nil {
		t.Fatalf("err = %v", err)
	}
	if n.Load() != 3 {
		t.Fatalf("requests = %d, want 3 (1 + 2 retries)", n.Load())
	}
}
