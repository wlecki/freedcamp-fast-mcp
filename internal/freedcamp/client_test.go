package freedcamp

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSigning(t *testing.T) {
	f := newFake(t)
	f.json("GET users/current", ok(map[string]any{"users": []any{map[string]any{"user_id": "1", "first_name": "A"}}}))
	c := f.client(t)
	c.now = func() time.Time { return time.Unix(1700000000, 0) }

	if _, err := c.WhoAmI(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := f.calls("GET users/current")[0].Query
	m := hmac.New(sha1.New, []byte("test-secret-456"))
	m.Write([]byte("test-key-123" + "1700000000"))
	want := hex.EncodeToString(m.Sum(nil))
	if q.Get("api_key") != "test-key-123" || q.Get("timestamp") != "1700000000" || q.Get("hash") != want {
		t.Fatalf("bad auth params: %v (want hash %s)", q, want)
	}
	if q.Get("api_secret") != "" {
		t.Fatal("the secret must never be sent")
	}
}

func TestNewRequiresSecret(t *testing.T) {
	if _, err := New(Config{APIKey: "k"}); err == nil {
		t.Fatal("expected an error without a secret")
	}
}

func TestJSONBody(t *testing.T) {
	f := newFake(t)
	f.json("POST comments", ok(map[string]any{"comments": []any{}}))
	f.json("GET tasks/7", fixture(t, "task_1528"))
	c := f.client(t)
	if _, err := c.AddTaskComment(context.Background(), "7", "hello"); err != nil {
		t.Fatal(err)
	}
	r := f.calls("POST comments")[0]
	if ct := r.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if r.Body["item_id"] != "7" || r.Body["app_id"] != "2" || r.Body["description"] != "hello" {
		t.Fatalf("body = %v", r.Body)
	}
}

func TestErrorEnvelopeAndScrubbing(t *testing.T) {
	f := newFake(t)
	f.on("GET tasks/1", func(*recorded) (int, any) {
		return 400, `{"http_code":400,"msg":"Bad key test-key-123 / test-secret-456","error_id":77,"data":{"errors":{"general":"nope"}}}`
	})
	_, err := f.client(t).Task(context.Background(), "1")
	var e *Error
	if !errors.As(err, &e) || e.Status != 400 || e.ErrorID != 77 {
		t.Fatalf("err = %#v", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "test-key-123") || strings.Contains(msg, "test-secret-456") {
		t.Fatalf("secret leaked: %s", msg)
	}
	if !strings.Contains(msg, "nope") {
		t.Fatalf("details missing: %s", msg)
	}
}

func TestEnvelopeHTTPCodeOn200(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks/1", map[string]any{"http_code": 401, "msg": "Wrong credentials", "error_id": 0, "data": map[string]any{}})
	_, err := f.client(t).Task(context.Background(), "1")
	var e *Error
	if !errors.As(err, &e) || e.Status != 401 {
		t.Fatalf("err = %v", err)
	}
}

func TestRetries(t *testing.T) {
	cases := []struct {
		name      string
		method    string
		status    int
		wantCalls int
	}{
		{"429 on POST is retried", "POST", 429, 3},
		{"500 on GET is retried", "GET", 500, 3},
		{"500 on POST is not retried (could duplicate)", "POST", 500, 1},
		{"416 on GET is retried", "GET", 416, 3},
		{"416 on POST is not retried", "POST", 416, 1},
		{"410 maintenance is not retried", "GET", 410, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			n := 0
			f.on(tc.method+" tasks", func(*recorded) (int, any) {
				n++
				if n < 3 {
					return tc.status, `{"http_code":` + strconv.Itoa(tc.status) + `,"msg":"err","error_id":0,"data":{},"maintenance":{"start_ts":1,"duration":60,"msg":""}}`
				}
				return 200, ok(map[string]any{"tasks": []any{}})
			})
			c := f.client(t)
			var err error
			if tc.method == "GET" {
				_, err = getAll[rawTask](context.Background(), c, "tasks", nil, "tasks", nil)
			} else {
				_, err = c.post(context.Background(), "tasks", map[string]any{})
			}
			if n != tc.wantCalls {
				t.Fatalf("calls = %d, want %d (err %v)", n, tc.wantCalls, err)
			}
			if tc.wantCalls == 1 && err == nil {
				t.Fatal("expected an error")
			}
			if tc.status == 410 && !strings.Contains(err.Error(), "maintenance") {
				t.Fatalf("410 error should mention maintenance: %v", err)
			}
		})
	}
}

func TestLimiterSpacesRequests(t *testing.T) {
	now := time.Now()
	l := &limiter{interval: 20 * time.Millisecond, now: time.Now}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.wait(context.Background()) }()
	}
	wg.Wait()
	if d := time.Since(now); d < 80*time.Millisecond {
		t.Fatalf("5 requests at 20ms spacing took only %v", d)
	}
}

func TestLimiterPauseBlocksEveryone(t *testing.T) {
	l := &limiter{interval: time.Millisecond, now: time.Now}
	l.pause(time.Now().Add(60 * time.Millisecond))
	start := time.Now()
	l.wait(context.Background())
	if d := time.Since(start); d < 50*time.Millisecond {
		t.Fatalf("wait returned after %v, before the pause ended", d)
	}
}

func TestLimiterHonoursContext(t *testing.T) {
	l := &limiter{interval: time.Millisecond, now: time.Now}
	l.pause(time.Now().Add(time.Hour))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := l.wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestPagingFollowsHasMore(t *testing.T) {
	f := newFake(t)
	f.on("GET milestones", func(r *recorded) (int, any) {
		off := r.Query.Get("offset")
		if r.Query.Get("limit") != "200" {
			t.Errorf("limit = %s", r.Query.Get("limit"))
		}
		switch off {
		case "0":
			return 200, okMore(map[string]any{"milestones": []any{map[string]any{"id": "1"}}}, true)
		case "200":
			return 200, okMore(map[string]any{"milestones": []any{map[string]any{"id": "2"}}}, false)
		}
		t.Errorf("unexpected offset %s", off)
		return 200, okMore(map[string]any{"milestones": []any{}}, false)
	})
	ms, err := f.client(t).Milestones(context.Background(), "5")
	if err != nil {
		t.Fatal(err)
	}
	// A short page with has_more=true must not stop the loop, and the
	// offset moves by the page size, not by the rows returned.
	if len(ms) != 2 || ms[1].ID != "2" {
		t.Fatalf("got %+v", ms)
	}
}

func TestPagingWithoutMetaStopsOnShortPage(t *testing.T) {
	f := newFake(t)
	f.json("GET discussions", ok(map[string]any{"discussions": []any{map[string]any{"id": "1", "title": "x"}}}))
	f.json("GET lists/3", ok(map[string]any{"lists": []any{}}))
	ds, err := f.client(t).Discussions(context.Background(), DiscussionFilter{ProjectID: "5"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 1 || len(f.calls("GET discussions")) != 1 {
		t.Fatalf("got %d discussions in %d calls", len(ds), len(f.calls("GET discussions")))
	}
}

func TestItemsAcceptsSingleObject(t *testing.T) {
	env := &envelope{Data: []byte(`{"tasks":{"id":5,"title":"t"}}`)}
	got, err := items[rawTask](env, "tasks")
	if err != nil || len(got) != 1 || got[0].ID != "5" {
		t.Fatalf("got %+v, %v", got, err)
	}
	env = &envelope{Data: []byte(`[]`)}
	if got, err := items[rawTask](env, "tasks"); err != nil || got != nil {
		t.Fatalf("empty array data: %+v, %v", got, err)
	}
}
