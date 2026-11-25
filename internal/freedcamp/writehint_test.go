package freedcamp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A comment or reply with no answer may still have been posted.
func TestCommentAndReplyMayBePosted(t *testing.T) {
	c := clientWith(t, &http.Client{Transport: failingTransport{}})
	_, err := c.AddTaskComment(ctx, "7", "hi")
	if err == nil || !strings.HasSuffix(err.Error(), "the comment may have been posted anyway, check with fc_task_get before retrying") {
		t.Errorf("comment: err = %v", err)
	}
	_, err = c.ReplyToDiscussion(ctx, "8", "hi")
	if err == nil || !strings.HasSuffix(err.Error(), "the reply may have been posted anyway, check with fc_discussion_get before retrying") {
		t.Errorf("reply: err = %v", err)
	}

	c = clientWith(t, &http.Client{Transport: hangingTransport{}})
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, err = c.AddTaskComment(short, "7", "hi")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "may have been posted anyway") {
		t.Errorf("deadline: err = %v", err)
	}
}

// A gateway can lose the answer to a write that worked, so a 5xx (and 416,
// the docs' "try again" server error) gets the hint. A POST is still sent
// only once.
func TestServerErrorMayExist(t *testing.T) {
	for _, status := range []int{500, 502, 503, 504, 416} {
		f := newFake(t)
		body := fmt.Sprintf(`{"http_code":%d,"msg":"oops","error_id":0,"data":{}}`, status)
		f.on("POST tasks", func(*recorded) (int, any) { return status, body })
		f.on("POST comments", func(*recorded) (int, any) { return status, body })
		c := f.client(t)
		if _, err := c.CreateTask(ctx, "1", TaskFields{Title: str("x")}); err == nil ||
			!strings.Contains(err.Error(), "the task may have been created anyway") {
			t.Errorf("%d create: err = %v", status, err)
		}
		if _, err := c.AddTaskComment(ctx, "7", "hi"); err == nil ||
			!strings.Contains(err.Error(), "the comment may have been posted anyway") {
			t.Errorf("%d comment: err = %v", status, err)
		}
		if _, err := c.ReplyToDiscussion(ctx, "8", "hi"); err == nil ||
			!strings.Contains(err.Error(), "the reply may have been posted anyway") {
			t.Errorf("%d reply: err = %v", status, err)
		}
		if n, m := len(f.calls("POST tasks")), len(f.calls("POST comments")); n != 1 || m != 2 {
			t.Errorf("%d: POST tasks %d, POST comments %d, want 1 and 2", status, n, m)
		}
	}
}

func TestCommentRefusedHasNoHint(t *testing.T) {
	f := newFake(t)
	f.on("POST comments", func(*recorded) (int, any) {
		return 400, `{"http_code":400,"msg":"Bad request","error_id":0,"data":{}}`
	})
	c := f.client(t)
	if _, err := c.AddTaskComment(ctx, "7", "hi"); err == nil || strings.Contains(err.Error(), "may have been") {
		t.Errorf("400: err = %v", err)
	}
	if _, err := c.AddTaskComment(ctx, "7", " "); err == nil || strings.Contains(err.Error(), "may have been") {
		t.Errorf("empty text: err = %v", err)
	}
}

// noHint fails if err is nil or says the write may have happened.
func noHint(t *testing.T, name string, err error) {
	t.Helper()
	if err == nil || strings.Contains(err.Error(), "may have been") {
		t.Errorf("%s: err = %v", name, err)
	}
}

// Nothing was sent, so nothing can exist: no hint.
func TestNotSentHasNoHint(t *testing.T) {
	f := newFake(t)
	c := f.client(t)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := c.CreateTask(cancelled, "1", TaskFields{Title: str("x")})
	noHint(t, "cancelled before the call", err)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v, want context.Canceled", err)
	}
	_, err = c.AddTaskComment(cancelled, "7", "hi")
	noHint(t, "comment cancelled before the call", err)

	c.lim.block(time.Now().Add(time.Hour))
	_, err = c.CreateTask(ctx, "1", TaskFields{Title: str("x")})
	noHint(t, "limiter block", err)
	if rateLimited(err) == nil {
		t.Errorf("block: err = %v, want a 429 error", err)
	}

	if n := len(f.calls("POST tasks")) + len(f.calls("POST comments")); n != 0 {
		t.Errorf("%d requests sent", n)
	}

	// Connection refused: the dial failed, nothing went out.
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	c, err = New(Config{APIKey: "k", APISecret: "s", BaseURL: srv.URL, MinInterval: time.Millisecond,
		Backoff: []time.Duration{time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateTask(ctx, "1", TaskFields{Title: str("x")})
	noHint(t, "connection refused", err)
	if err == nil || !strings.HasPrefix(err.Error(), "network error: ") {
		t.Errorf("refused: err = %v", err)
	}
}

// A create whose context ends while it waits in the limiter queue was
// never sent.
func TestLimiterQueuedCreateHasNoHint(t *testing.T) {
	f := newFake(t)
	c := f.client(t)
	c.lim.pause(time.Now().Add(time.Hour))
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, err := c.CreateTask(short, "1", TaskFields{Title: str("x")})
	noHint(t, "queued create", err)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	_, err = c.ReplyToDiscussion(short, "8", "hi")
	noHint(t, "queued reply", err)
	if n := len(f.calls("POST tasks")) + len(f.calls("POST comments")); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

// Bulk create: the row that was queued when the context ended says it
// failed, not that it may exist.
func TestLimiterQueuedBulkRowHasNoHint(t *testing.T) {
	f := newFake(t)
	c := f.client(t)
	c.lim.pause(time.Now().Add(time.Hour))
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	rep, err := c.CreateTasks(short, "1", []NewTask{{Title: "a"}, {Title: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rep.Results {
		if r.Status != "error" || strings.Contains(r.Error, "may have been") {
			t.Errorf("row %d = %+v", r.Index, r)
		}
	}
	if n := len(f.calls("POST tasks")); n != 0 {
		t.Errorf("%d POSTs sent", n)
	}
}
