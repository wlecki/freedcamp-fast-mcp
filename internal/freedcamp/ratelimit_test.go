package freedcamp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const tooMany = `{"http_code":429,"msg":"Too many requests","error_id":0,"data":{}}`

func TestDefaultInterval(t *testing.T) {
	c, err := New(Config{APIKey: "k", APISecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if c.lim.interval != time.Second {
		t.Fatalf("interval = %v", c.lim.interval)
	}
	if len(c.backoff) != 2 {
		t.Fatalf("backoff = %v, want 2 short retries", c.backoff)
	}
}

func Test429FailsFastWithHint(t *testing.T) {
	f := newFake(t)
	f.on("GET tasks/1", func(*recorded) (int, any) { return 429, tooMany })
	_, err := f.client(t).Task(context.Background(), "1")
	if n := len(f.calls("GET tasks/1")); n != 3 {
		t.Fatalf("calls = %d, want 1 + 2 retries", n)
	}
	e := rateLimited(err)
	if e == nil || e.RetryAfter != time.Minute {
		t.Fatalf("err = %#v", err)
	}
	if !strings.Contains(err.Error(), "rate limited by Freedcamp, retry in about 60 s") {
		t.Fatalf("err = %v", err)
	}
}

// The fake can't set headers, so this one has its own server.
func Test429RetryAfterLongerThanBackoffFailsAtOnce(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(429)
		w.Write([]byte(tooMany))
	}))
	defer srv.Close()
	c, err := New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, MinInterval: time.Millisecond, Backoff: []time.Duration{time.Millisecond, time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.post(context.Background(), "tasks", nil)
	if n != 1 {
		t.Fatalf("calls = %d, want 1 (Retry-After is past our backoff)", n)
	}
	if e := rateLimited(err); e == nil || e.RetryAfter != 30*time.Second || !strings.Contains(e.Message, "about 30 s") {
		t.Fatalf("err = %v", err)
	}
}

func TestRetryAfterParsing(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"":                              0,
		"12":                            12 * time.Second,
		"-3":                            0,
		"soon":                          0,
		"Thu, 01 Jan 2026 12:00:20 GMT": 20 * time.Second,
		"Thu, 01 Jan 2026 11:00:00 GMT": 0,
	}
	for h, want := range cases {
		if got := retryAfter(h, now); got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", h, got, want)
		}
	}
}

func TestLimiterPauseHoldsSleepers(t *testing.T) {
	l := &limiter{interval: time.Millisecond, now: time.Now}
	start := time.Now()
	l.next = start.Add(20 * time.Millisecond) // a slot already handed out
	done := make(chan time.Duration, 1)
	go func() {
		l.wait(context.Background())
		done <- time.Since(start)
	}()
	time.Sleep(5 * time.Millisecond)
	l.pause(start.Add(80 * time.Millisecond))
	if d := <-done; d < 75*time.Millisecond {
		t.Fatalf("sleeping request fired after %v, during the pause", d)
	}
}

func TestLimiterPauseWhileSleepingHonoursContext(t *testing.T) {
	l := &limiter{interval: time.Millisecond, now: time.Now}
	l.next = time.Now().Add(10 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	go func() {
		time.Sleep(2 * time.Millisecond)
		l.pause(time.Now().Add(time.Hour))
	}()
	if err := l.wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestBulkCreateStopsAfterRateLimit(t *testing.T) {
	f := newFake(t)
	f.on("POST tasks", func(r *recorded) (int, any) {
		if r.Body["title"] == "limited" {
			return 429, tooMany
		}
		return 200, ok(map[string]any{"tasks": []any{map[string]any{"id": "1528"}}})
	})
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	rep, err := f.client(t).CreateTasks(context.Background(), "305", []NewTask{{Title: "a"}, {Title: "limited"}, {Title: "b"}, {Title: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("POST tasks")); n != 4 {
		t.Fatalf("POST calls = %d, want 1 + 3 for the limited row and none after", n)
	}
	if len(rep.Results) != 4 || rep.Results[0].Status != "created" || !strings.Contains(rep.Results[1].Error, "rate limited") {
		t.Fatalf("report = %+v", rep)
	}
	for _, r := range rep.Results[2:] {
		if r.Status != "error" || !strings.HasPrefix(r.Error, "not attempted: rate limited by Freedcamp") || r.Title == "" {
			t.Errorf("row %d = %+v", r.Index, r)
		}
	}
	if *rep.Created != 1 || rep.Failed != 3 {
		t.Fatalf("counts: created %d failed %d", *rep.Created, rep.Failed)
	}
}

func TestBulkUpdateStopsAfterRateLimit(t *testing.T) {
	f := newFake(t)
	f.on("POST tasks/batch", func(*recorded) (int, any) { return 429, tooMany })
	rep, err := f.client(t).UpdateTasks(context.Background(), []TaskUpdate{
		{TaskID: "1", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "2", Fields: TaskFields{Priority: num(1)}},
		{TaskID: "3", Fields: TaskFields{ListID: str("9")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("POST tasks/batch")); n != 3 {
		t.Fatalf("batch calls = %d, want only the first group (1 + 2 retries)", n)
	}
	if !strings.Contains(rep.Results[0].Error, "batch edit failed") || !strings.Contains(rep.Results[0].Error, "rate limited") {
		t.Fatalf("row 0 = %+v", rep.Results[0])
	}
	for _, r := range rep.Results[1:] {
		if r.Status != "error" || !strings.HasPrefix(r.Error, "not attempted: rate limited") {
			t.Errorf("row %d = %+v", r.Index, r)
		}
	}
	if rep.Failed != 3 {
		t.Fatalf("failed = %d", rep.Failed)
	}
}

func TestBulkUpdateSurfacesGeneralError(t *testing.T) {
	f := newFake(t)
	f.json("POST tasks/batch", ok(map[string]any{
		"tasks":  []any{map[string]any{"id": "1", "title": "t", "priority": 3}},
		"errors": map[string]any{"general": "Some tasks could not be saved"},
	}))
	rep, err := f.client(t).UpdateTasks(context.Background(), []TaskUpdate{
		{TaskID: "1", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "2", Fields: TaskFields{Priority: num(3)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Results[0].Status != "updated" {
		t.Fatalf("row 0 = %+v", rep.Results[0])
	}
	if r := rep.Results[1]; r.Status != "error" || !strings.Contains(r.Error, "Some tasks could not be saved") {
		t.Fatalf("row 1 = %+v", r)
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "general: Some tasks could not be saved") {
		t.Fatalf("warnings = %v", rep.Warnings)
	}
	if n := len(f.calls("GET tasks/2")); n != 0 {
		t.Fatalf("a row covered by a general error must not be read back, got %d reads", n)
	}
}

func TestBulkUpdateStopsAfterRateLimitedReadBack(t *testing.T) {
	f := newFake(t)
	f.on("POST tasks/batch", func(r *recorded) (int, any) {
		// Nothing comes back, so every row has to be read back.
		return 200, ok(map[string]any{"tasks": []any{}})
	})
	f.on("GET tasks/2", func(*recorded) (int, any) { return 429, tooMany })
	rep, err := f.client(t).UpdateTasks(context.Background(), []TaskUpdate{
		{TaskID: "2", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "3", Fields: TaskFields{Priority: num(3)}},
		{TaskID: "4", Fields: TaskFields{Priority: num(1)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("GET tasks/3")); n != 0 {
		t.Fatalf("read task 3 back %d times after a 429", n)
	}
	if n := len(f.calls("POST tasks/batch")); n != 1 {
		t.Fatalf("batch calls = %d, want 1", n)
	}
	if r := rep.Results[1]; r.Status != "error" || !strings.Contains(r.Error, "not read back: rate limited") {
		t.Fatalf("row 1 = %+v", r)
	}
	if r := rep.Results[2]; !strings.HasPrefix(r.Error, "not attempted: rate limited") {
		t.Fatalf("row 2 = %+v", r)
	}
}

func TestBulkUpdateSinglesStopAfterRateLimit(t *testing.T) {
	f := newFake(t)
	f.on("POST tasks/5", func(*recorded) (int, any) { return 429, tooMany })
	rep, err := f.client(t).UpdateTasks(context.Background(), []TaskUpdate{
		{TaskID: "5", Fields: TaskFields{ListID: str("9")}},
		{TaskID: "6", Fields: TaskFields{ListID: str("9")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rep.Results[0].Error, "rate limited") || !strings.HasPrefix(rep.Results[1].Error, "not attempted: rate limited") {
		t.Fatalf("report = %+v", rep.Results)
	}
	if n := len(f.calls("POST tasks/6")); n != 0 {
		t.Fatalf("task 6 was sent after a 429")
	}
}
