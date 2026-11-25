package freedcamp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Midnight in Berlin, written in UTC so the test doesn't trust the zone
// code it checks. Winter is UTC+1, summer UTC+2.
var (
	berlinJan15 = time.Date(2026, 1, 14, 23, 0, 0, 0, time.UTC).Unix()
	berlinJul15 = time.Date(2026, 7, 14, 22, 0, 0, 0, time.UTC).Unix()
)

func currentUser(zone string) map[string]any {
	return ok(map[string]any{"users": []any{map[string]any{"user_id": "1", "first_name": "A", "timezone": zone}}})
}

func datedTask(id string, due, start int64) map[string]any {
	return map[string]any{"id": id, "title": "t" + id, "status": 0, "list_id": "7", "due_ts": due, "start_ts": start}
}

func zoneClient(t *testing.T, f *fakeAPI, zone string) *Client {
	t.Helper()
	c, err := New(Config{
		APIKey: "k", APISecret: "s", BaseURL: f.srv.URL + "/api/v1",
		MinInterval: time.Millisecond, Backoff: []time.Duration{time.Millisecond},
		TimeZone: zone,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestDatesReadInAccountZone(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser("Europe/Berlin"))
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, berlinJul15)}}))
	task, err := f.client(t).Task(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if deref(task.DueDate) != "2026-01-15" || deref(task.StartDate) != "2026-07-15" {
		t.Fatalf("due %s, start %s", deref(task.DueDate), deref(task.StartDate))
	}
}

// Kiritimati (UTC+14) is ahead of every host zone, so this fails on any
// host if the host zone is used.
func TestDatesReadFarEastZone(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser("Pacific/Kiritimati"))
	midnight := time.Date(2026, 1, 14, 10, 0, 0, 0, time.UTC).Unix()
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", midnight, midnight)}}))
	task, err := f.client(t).Task(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if deref(task.DueDate) != "2026-01-15" || deref(task.StartDate) != "2026-01-15" {
		t.Fatalf("due %s, start %s", deref(task.DueDate), deref(task.StartDate))
	}
}

// A zone the API sends as a number can't be loaded: whoami still works
// and dates use the host zone.
func TestNumericAccountZone(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", ok(map[string]any{"users": []any{map[string]any{"user_id": "1", "first_name": "A", "timezone": 42}}}))
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, 0)}}))
	c := f.client(t)
	if me, err := c.WhoAmI(ctx); err != nil || me.UserID != "1" {
		t.Fatalf("whoami: %+v %v", me, err)
	}
	task, err := c.Task(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if host := time.Unix(berlinJan15, 0).In(time.Local).Format("2006-01-02"); deref(task.DueDate) != host {
		t.Fatalf("due %s, want host day %s", deref(task.DueDate), host)
	}
}

func TestNoDatesNoLookup(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", 0, 0)}}))
	if _, err := f.client(t).Task(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET users/current")); n != 0 {
		t.Fatalf("%d zone lookups for a task without dates", n)
	}
}

// The date goes out as the same string and the fake stores it as Berlin
// midnight, like Freedcamp. Reading it back must give the same day, with
// no warning.
func TestDueDateRoundTrip(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser("Europe/Berlin"))
	var due atomic.Int64
	f.on("POST tasks/1", func(r *recorded) (int, any) {
		if r.Body["due_date"] == "2026-01-15" {
			due.Store(berlinJan15)
		}
		return 200, ok(map[string]any{"tasks": []any{map[string]any{"id": "1"}}})
	})
	f.on("GET tasks/1", func(*recorded) (int, any) {
		return 200, ok(map[string]any{"tasks": []any{datedTask("1", due.Load(), 0)}})
	})
	f.on("POST milestones/5", func(r *recorded) (int, any) {
		if r.Body["due_date"] == "2026-07-15" {
			due.Store(berlinJul15)
		}
		return 200, ok(map[string]any{"milestones": []any{map[string]any{"id": "5"}}})
	})
	f.on("GET milestones/5", func(*recorded) (int, any) {
		return 200, ok(map[string]any{"milestones": []any{map[string]any{"id": "5", "title": "m", "due_ts": due.Load()}}})
	})
	c := f.client(t)

	task, err := c.UpdateTask(ctx, "1", TaskFields{DueDate: str("2026-01-15")})
	if err != nil {
		t.Fatal(err)
	}
	if deref(task.DueDate) != "2026-01-15" || len(task.Warnings) > 0 {
		t.Fatalf("task due %s, warnings %v", deref(task.DueDate), task.Warnings)
	}
	m, err := c.UpdateMilestone(ctx, "5", "", MilestoneFields{DueDate: str("2026-07-15")})
	if err != nil {
		t.Fatal(err)
	}
	if deref(m.DueDate) != "2026-07-15" || len(m.Warnings) > 0 {
		t.Fatalf("milestone due %s, warnings %v", deref(m.DueDate), m.Warnings)
	}
}

// Like TestDueDateRoundTrip for the start date, then clearing it.
func TestStartDateRoundTrip(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser("Europe/Berlin"))
	var start atomic.Int64
	f.on("POST tasks/1", func(r *recorded) (int, any) {
		switch r.Body["start_date"] {
		case "2026-07-15":
			start.Store(berlinJul15)
		case "":
			start.Store(0)
		}
		return 200, ok(map[string]any{"tasks": []any{map[string]any{"id": "1"}}})
	})
	f.on("GET tasks/1", func(*recorded) (int, any) {
		return 200, ok(map[string]any{"tasks": []any{datedTask("1", 0, start.Load())}})
	})
	c := f.client(t)

	task, err := c.UpdateTask(ctx, "1", TaskFields{StartDate: str("2026-07-15")})
	if err != nil {
		t.Fatal(err)
	}
	if deref(task.StartDate) != "2026-07-15" || len(task.Warnings) > 0 {
		t.Fatalf("start %s, warnings %v", deref(task.StartDate), task.Warnings)
	}
	task, err = c.UpdateTask(ctx, "1", TaskFields{StartDate: str("")})
	if err != nil {
		t.Fatal(err)
	}
	if task.StartDate != nil || len(task.Warnings) > 0 {
		t.Fatalf("start %s, warnings %v", deref(task.StartDate), task.Warnings)
	}
	if b := f.calls("POST tasks/1")[1].Body; b["start_date"] != "" {
		t.Fatalf("clear body = %v", b)
	}
}

func TestTimeZoneOverrideWins(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser("America/New_York"))
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, 0)}}))
	task, err := zoneClient(t, f, "Europe/Berlin").Task(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if deref(task.DueDate) != "2026-01-15" {
		t.Fatalf("due %s", deref(task.DueDate))
	}
	if n := len(f.calls("GET users/current")); n != 0 {
		t.Fatalf("%d zone lookups with an override", n)
	}
}

func TestInvalidTimeZone(t *testing.T) {
	_, err := New(Config{APIKey: "k", APISecret: "s", TimeZone: "Mars/Olympus"})
	if err == nil || !strings.Contains(err.Error(), "Mars/Olympus") {
		t.Fatalf("err = %v", err)
	}
}

// logLines collects the zone cache's log lines.
func logLines(c *Client) *[]string {
	var mu sync.Mutex
	var lines []string
	c.zone.logf = func(format string, args ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	return &lines
}

// A failed lookup is one request, then the host zone is used without
// asking again until the retry time.
func TestZoneLookupFailureFallsBackAndRetries(t *testing.T) {
	f := newFake(t)
	var failing atomic.Bool
	failing.Store(true)
	f.on("GET users/current", func(*recorded) (int, any) {
		if failing.Load() {
			return 500, `{"http_code":500,"msg":"down","error_id":0,"data":{}}`
		}
		return 200, currentUser("Europe/Berlin")
	})
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, berlinJul15)}}))
	c := f.client(t)
	logs := logLines(c)
	lookups := func() int { return len(f.calls("GET users/current")) }
	host := time.Unix(berlinJan15, 0).In(time.Local).Format("2006-01-02")

	for range 3 {
		task, err := c.Task(ctx, "1")
		if err != nil {
			t.Fatalf("a failed zone lookup must not fail the call: %v", err)
		}
		if deref(task.DueDate) != host {
			t.Fatalf("fallback due %s, want host day %s", deref(task.DueDate), host)
		}
	}
	if n := lookups(); n != 1 {
		t.Fatalf("%d lookups for 3 calls in one retry window, want 1", n)
	}

	// Still failing when the window ends: one more request, no new log.
	c.zone.retryAt = time.Time{}
	c.Task(ctx, "1")
	if n := lookups(); n != 2 {
		t.Fatalf("%d lookups after the window, want 2", n)
	}

	failing.Store(false)
	c.zone.retryAt = time.Time{}
	for range 3 {
		task, err := c.Task(ctx, "1")
		if err != nil {
			t.Fatal(err)
		}
		if deref(task.DueDate) != "2026-01-15" {
			t.Fatalf("after recovery due %s", deref(task.DueDate))
		}
	}
	if n := lookups(); n != 3 {
		t.Fatalf("%d lookups after the API came back, want 3", n)
	}
	if len(*logs) != 2 || !strings.Contains((*logs)[0], "can't read the account time zone") ||
		!strings.Contains((*logs)[1], "after earlier failures") {
		t.Fatalf("logs = %q", *logs)
	}
}

// Parallel callers during a failing lookup share one request per window.
func TestZoneLookupFailingParallelOneRequest(t *testing.T) {
	f := newFake(t)
	f.on("GET users/current", func(*recorded) (int, any) {
		return 500, `{"http_code":500,"msg":"down","error_id":0,"data":{}}`
	})
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, 0)}}))
	c := f.client(t)
	logLines(c)
	for window := 1; window <= 2; window++ {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if _, err := c.Task(ctx, "1"); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if n := len(f.calls("GET users/current")); n != window {
			t.Fatalf("window %d: %d lookups, want %d", window, n, window)
		}
		c.zone.retryAt = time.Time{}
	}
}

// The lookup is a single attempt: a 5xx is not retried and doesn't pause
// the limiter, and a 429 doesn't block other calls.
func TestZoneLookupSingleAttempt(t *testing.T) {
	for _, status := range []int{503, 429} {
		f := newFake(t)
		f.on("GET users/current", func(*recorded) (int, any) {
			return status, fmt.Sprintf(`{"http_code":%d,"msg":"no","error_id":0,"data":{}}`, status)
		})
		f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, 0)}}))
		c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: f.srv.URL + "/api/v1",
			MinInterval: time.Millisecond, Backoff: []time.Duration{10 * time.Second, 10 * time.Second}})
		if err != nil {
			t.Fatal(err)
		}
		logLines(c)
		start := time.Now()
		for range 2 {
			if _, err := c.Task(ctx, "1"); err != nil {
				t.Fatalf("%d: %v", status, err)
			}
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("%d: two calls took %v, the lookup waited on a backoff", status, d)
		}
		if n := len(f.calls("GET users/current")); n != 1 {
			t.Fatalf("%d: %d lookups, want 1", status, n)
		}
		if n := len(f.calls("GET tasks/1")); n != 2 {
			t.Fatalf("%d: %d task reads, want 2", status, n)
		}
	}
}

// A caller waiting for another caller's lookup returns when its context
// ends. A cancelled lookup starts no retry window and logs nothing.
func TestZoneLockWaitHonoursContext(t *testing.T) {
	f := newFake(t)
	arrived := make(chan struct{})
	release := make(chan struct{})
	var first sync.Once
	f.on("GET users/current", func(*recorded) (int, any) {
		first.Do(func() { close(arrived) })
		<-release
		return 200, currentUser("Europe/Berlin")
	})
	c := f.client(t)
	logs := logLines(c)

	holder, cancelHolder := context.WithCancel(ctx)
	done := make(chan *time.Location)
	go func() { done <- c.dateZone(holder) }()
	<-arrived

	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	loc := c.dateZone(short)
	waited := time.Since(start)
	if loc != time.Local || waited > 500*time.Millisecond {
		t.Fatalf("waiter got %v after %v", loc, waited)
	}
	t.Logf("cancelled waiter returned after %v", waited)

	cancelHolder()
	if loc := <-done; loc != time.Local {
		t.Fatalf("cancelled holder got %v", loc)
	}
	close(release)
	if !c.zone.retryAt.IsZero() || len(*logs) != 0 {
		t.Fatalf("cancelled lookup: retryAt %v, logs %q", c.zone.retryAt, *logs)
	}
	// The next caller asks again at once.
	if loc := c.dateZone(ctx); loc.String() != "Europe/Berlin" {
		t.Fatalf("next caller got %v", loc)
	}
}

func TestUnusableAccountZoneFallsBackOnce(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser(""))
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, 0)}}))
	c := f.client(t)
	host := time.Unix(berlinJan15, 0).In(time.Local).Format("2006-01-02")
	for range 2 {
		task, err := c.Task(ctx, "1")
		if err != nil {
			t.Fatal(err)
		}
		if deref(task.DueDate) != host {
			t.Fatalf("due %s, want host day %s", deref(task.DueDate), host)
		}
	}
	if n := len(f.calls("GET users/current")); n != 1 {
		t.Fatalf("%d lookups, an empty zone should be kept", n)
	}
}

func TestZoneLookupOnceForManyDates(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", currentUser("Europe/Berlin"))
	f.json("GET tasks", okMore(map[string]any{"tasks": []any{
		datedTask("1", berlinJan15, berlinJul15), datedTask("2", berlinJul15, 0), datedTask("3", berlinJan15, berlinJan15),
	}}, false))
	f.json("GET tasks/1", ok(map[string]any{"tasks": []any{datedTask("1", berlinJan15, berlinJul15)}}))
	f.json("GET milestones", ok(map[string]any{"milestones": []any{map[string]any{"id": "5", "title": "m", "due_ts": berlinJul15}}}))
	c := f.client(t)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := c.FindTasks(ctx, TaskFilter{ProjectID: "9"}); err != nil {
				t.Error(err)
			}
			if _, err := c.Task(ctx, "1"); err != nil {
				t.Error(err)
			}
			if _, err := c.Milestones(ctx, "9"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(f.calls("GET users/current")); n != 1 {
		t.Fatalf("%d zone lookups, want 1", n)
	}
	res, err := c.FindTasks(ctx, TaskFilter{ProjectID: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if got := deref(res.Tasks[1].DueDate); got != "2026-07-15" {
		t.Fatalf("due %s", got)
	}
	if got := deref(res.Tasks[0].StartDate); got != "2026-07-15" {
		t.Fatalf("start %s", got)
	}
}

func TestTsToDateNoDate(t *testing.T) {
	if tsToDate(0, time.UTC) != nil || tsToDate(-3600, time.UTC) != nil {
		t.Fatal("zero and negative timestamps mean no date")
	}
}
