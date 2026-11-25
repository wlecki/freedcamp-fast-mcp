// Package freedcamp is a small client for the Freedcamp public API
// (https://freedcamp.com/help_/tutorials/wiki/wiki_public/view/DFaab).
//
// client.go only knows about HTTP: signing, JSON bodies, the response
// envelope, retries and the shared rate limiter. The Freedcamp operations
// live in the other files of this package. Nothing here knows about MCP.
package freedcamp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultBaseURL = "https://freedcamp.com/api/v1"

	// pageSize is the documented maximum (and default) limit for paged
	// endpoints like /tasks and /milestones.
	pageSize = 200

	// maxPages stops a paging loop that never ends because the API keeps
	// saying has_more. 500 pages of 200 is 100k items.
	maxPages = 500

	maxBody = 32 << 20
)

// Application ids from the docs (the constants wiki page itself is not
// public, these come from the main API page).
const (
	AppTasks       = 2
	AppDiscussions = 3
	AppMilestones  = 4
)

// DefaultBackoff is how long to wait before each retry. Kept short on
// purpose: MCP clients time out a tool call after a minute or two, so after
// these retries a 429 is returned as an error that says when to try again.
var DefaultBackoff = []time.Duration{5 * time.Second, 15 * time.Second}

// DefaultInterval is the minimum gap between two requests. Freedcamp doesn't
// publish an API limit. Its official MCP server documents 60 requests a
// minute per key, which is the best hint we have for the API itself.
const DefaultInterval = time.Second

// rateLimitHint is the "retry in about N s" we report after a 429 when the
// response has no Retry-After header.
const rateLimitHint = 60 * time.Second

// Config holds what the client needs. Only APIKey and APISecret are required.
type Config struct {
	APIKey    string
	APISecret string
	BaseURL   string
	UserAgent string

	HTTPClient *http.Client

	// MinInterval is the minimum gap between two requests, across all
	// goroutines. Zero means DefaultInterval.
	MinInterval time.Duration

	// Backoff overrides DefaultBackoff. Its length is the number of retries.
	Backoff []time.Duration

	// Now overrides time.Now, for tests.
	Now func() time.Time

	// TrustWriteResponse uses the item in a write's response, when it has
	// it in full, instead of reading the item back with a GET. Off by
	// default: nobody has checked yet that the live API answers with the
	// stored item and not an echo of the request.
	TrustWriteResponse bool

	// TimeZone is the IANA name (like Europe/Berlin) of the zone that due
	// and start dates are stored in. Empty means the current user's zone
	// from /users/current.
	TimeZone string
}

// Client sends signed requests to the Freedcamp API. It is safe for
// concurrent use: every request goes through one shared limiter, so parallel
// tool calls can't push the account over the rate limit.
type Client struct {
	key, secret string
	base        string
	ua          string
	http        *http.Client
	backoff     []time.Duration
	now         func() time.Time
	lim         *limiter
	trustWrites bool
	zone        *zoneCache // shared by copies of the client
}

// New returns a client. It fails if the key or the secret is missing: only
// secured keys are supported, because unsecured keys expire after 30 days
// and the API refuses every DELETE made with them.
func New(cfg Config) (*Client, error) {
	if cfg.APIKey == "" || cfg.APISecret == "" {
		return nil, errors.New("freedcamp: API key and API secret are both required (use a secured key)")
	}
	c := &Client{
		key:     cfg.APIKey,
		secret:  cfg.APISecret,
		base:    strings.TrimRight(cfg.BaseURL, "/"),
		ua:      cfg.UserAgent,
		http:    cfg.HTTPClient,
		backoff: cfg.Backoff,
		now:     cfg.Now,

		trustWrites: cfg.TrustWriteResponse,
		zone:        newZoneCache(),
	}
	if cfg.TimeZone != "" {
		loc, err := time.LoadLocation(cfg.TimeZone)
		if err != nil {
			return nil, fmt.Errorf("freedcamp: time zone %q is not a valid IANA name like Europe/Berlin: %v", cfg.TimeZone, err)
		}
		c.zone.loc.Store(loc)
	}
	if c.base == "" {
		c.base = DefaultBaseURL
	}
	if c.ua == "" {
		c.ua = "freedcamp-mcp"
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: 30 * time.Second}
	}
	if c.backoff == nil {
		c.backoff = DefaultBackoff
	}
	if c.now == nil {
		c.now = time.Now
	}
	interval := cfg.MinInterval
	if interval == 0 {
		interval = DefaultInterval
	}
	// A 429 count older than two of our longest backoffs (plus a slot) is
	// from an earlier burst, not this one.
	var longest time.Duration
	for _, d := range c.backoff {
		longest = max(longest, d)
	}
	c.lim = &limiter{interval: interval, now: c.now, strikeTTL: 2*longest + interval}
	return c, nil
}

// Error is an error returned by the API, or a transport error. The message
// never contains the API key, the secret or the request hash.
type Error struct {
	Status  int // HTTP status, 0 for network errors
	Message string
	ErrorID int64

	// RetryAfter is set on a 429: roughly how long to wait before trying
	// again.
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.Status > 0 {
		fmt.Fprintf(&b, "HTTP %d: ", e.Status)
	}
	b.WriteString(e.Message)
	if e.ErrorID > 0 {
		fmt.Fprintf(&b, " (Freedcamp error_id %d)", e.ErrorID)
	}
	return b.String()
}

// notSent wraps an error from before the request reached the server: a
// limiter wait, a context that ended first or a failed dial. The message
// is unchanged.
type notSent struct{ err error }

func (e *notSent) Error() string { return e.err.Error() }
func (e *notSent) Unwrap() error { return e.err }

// wasNotSent reports whether err says the request never reached the
// server, so a write can't have happened.
func wasNotSent(err error) bool {
	var ns *notSent
	return errors.As(err, &ns)
}

// IsNotFound reports whether err is an API 404.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// rateLimited returns the 429 error in err, or nil.
func rateLimited(err error) *Error {
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusTooManyRequests {
		return e
	}
	return nil
}

type meta struct {
	HasMore    FlexBool `json:"has_more"`
	TotalCount FlexInt  `json:"total_count"`
}

type envelope struct {
	HTTPCode    FlexInt         `json:"http_code"`
	Msg         string          `json:"msg"`
	ErrorID     FlexInt         `json:"error_id"`
	Data        json.RawMessage `json:"data"`
	Meta        *meta           `json:"meta"`
	Maintenance *struct {
		StartTS  FlexInt `json:"start_ts"`
		Duration FlexInt `json:"duration"`
		Msg      string  `json:"msg"`
	} `json:"maintenance"`
}

func (c *Client) sign(q url.Values) {
	ts := strconv.FormatInt(c.now().Unix(), 10)
	m := hmac.New(sha1.New, []byte(c.secret))
	m.Write([]byte(c.key + ts))
	q.Set("api_key", c.key)
	q.Set("timestamp", ts)
	q.Set("hash", hex.EncodeToString(m.Sum(nil)))
}

// scrub removes the key, the secret and any hash value from s.
func (c *Client) scrub(s string, q url.Values) string {
	for _, v := range []string{c.secret, c.key, q.Get("hash")} {
		if len(v) > 4 {
			s = strings.ReplaceAll(s, v, "***")
		}
	}
	return s
}

// do sends one request and decodes the envelope. body, if not nil, is sent
// as a raw JSON body, which is the current format in the docs.
//
// once sends a single attempt: no retries, and a 429 neither pauses nor
// blocks the limiter. It is for lookups that have a fallback.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, once bool) (*envelope, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, &notSent{fmt.Errorf("freedcamp: encoding request body: %w", err)}
		}
	}
	if query == nil {
		query = url.Values{}
	}

	for attempt := 0; ; attempt++ {
		if err := c.lim.wait(ctx); err != nil {
			return nil, &notSent{err}
		}

		q := cloneValues(query)
		c.sign(q)
		u := c.base + "/" + strings.TrimLeft(path, "/") + "?" + q.Encode()

		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, &notSent{&Error{Message: c.scrub(err.Error(), q)}}
		}
		req.Header.Set("User-Agent", c.ua)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		if err := ctx.Err(); err != nil {
			return nil, &notSent{err}
		}
		resp, err := c.http.Do(req)
		if err != nil {
			// A failed dial means no connection, so nothing was sent.
			var op *net.OpError
			dial := errors.As(err, &op) && op.Op == "dial"
			if ctx.Err() != nil {
				if dial {
					return nil, &notSent{ctx.Err()}
				}
				return nil, ctx.Err()
			}
			// Only retry reads: a create that timed out may still have
			// gone through, and retrying it would make a duplicate.
			if !once && method == http.MethodGet && attempt < len(c.backoff) {
				c.lim.pause(c.now().Add(c.backoff[attempt]))
				continue
			}
			e := &Error{Message: "network error: " + c.scrub(err.Error(), q)}
			if dial {
				return nil, &notSent{e}
			}
			return nil, e
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		if err != nil {
			return nil, &Error{Status: resp.StatusCode, Message: "reading response: " + c.scrub(err.Error(), q)}
		}

		var env envelope
		var jsonErr error
		if len(bytes.TrimSpace(raw)) > 0 {
			jsonErr = json.Unmarshal(raw, &env)
		}
		// The docs don't say whether meta sits next to data or inside it.
		if env.Meta == nil && len(env.Data) > 0 && env.Data[0] == '{' {
			var inner struct {
				Meta *meta `json:"meta"`
			}
			if json.Unmarshal(env.Data, &inner) == nil {
				env.Meta = inner.Meta
			}
		}
		status := resp.StatusCode
		if status < 400 && jsonErr == nil && env.HTTPCode >= 400 {
			status = int(env.HTTPCode)
		}
		if status != http.StatusTooManyRequests {
			c.lim.notLimited()
		}

		if status < 400 {
			if jsonErr != nil {
				return nil, &Error{Status: status, Message: "response is not JSON: " + c.scrub(snippet(raw), q)}
			}
			return &env, nil
		}

		if status == http.StatusTooManyRequests && once {
			// Leave the limiter alone: the next real request finds out
			// about the limit by itself.
			ra := retryAfter(resp.Header.Get("Retry-After"), c.now())
			if ra <= 0 {
				ra = rateLimitHint
			}
			return nil, rateLimitError(ra)
		}
		if status == http.StatusTooManyRequests {
			// The 429s in a row are counted across all callers, so
			// parallel calls share one round of backoff instead of each
			// spending its own. attempt still bounds this request, in
			// case other callers get answers in between.
			strike := max(c.lim.limited(), attempt)
			// Wait what the server asks for, but never longer than our
			// longest backoff: past that, fail and say when to retry.
			ra := retryAfter(resp.Header.Get("Retry-After"), c.now())
			if strike < len(c.backoff) && ra <= c.backoff[len(c.backoff)-1] {
				d := max(c.backoff[strike], ra)
				c.lim.pause(c.now().Add(d))
				continue
			}
			if ra <= 0 {
				ra = rateLimitHint
			}
			// Remember it, so the next calls fail at once instead of
			// spending more requests on 429s.
			c.lim.block(c.now().Add(ra))
			return nil, rateLimitError(ra)
		}
		if !once && c.retryable(method, status) && attempt < len(c.backoff) {
			// Move the shared gate, so every other request waits too.
			c.lim.pause(c.now().Add(c.backoff[attempt]))
			continue
		}
		return nil, c.apiError(status, raw, &env, jsonErr, q)
	}
}

// retryable is for statuses other than 429, which do() handles itself (a
// 429 is refused before doing anything, so it's safe to resend any method).
func (c *Client) retryable(method string, status int) bool {
	switch status {
	case 500, 502, 503, 504,
		// The docs define 416 as "Server error occurred, please try one
		// more time".
		http.StatusRequestedRangeNotSatisfiable:
		return method == http.MethodGet
	}
	// 410 is maintenance. The docs say not to retry more often than once
	// a minute, so report it right away instead of blocking the tool call.
	return false
}

func (c *Client) apiError(status int, raw []byte, env *envelope, jsonErr error, q url.Values) error {
	e := &Error{Status: status}
	if jsonErr != nil {
		e.Message = snippet(raw)
		return scrubbed(c, e, q)
	}
	e.Message = env.Msg
	e.ErrorID = int64(env.ErrorID)
	var data struct {
		Errors json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(env.Data, &data) == nil && len(data.Errors) > 0 && string(data.Errors) != "null" && string(data.Errors) != "[]" && string(data.Errors) != "{}" {
		e.Message += " | " + truncate(string(data.Errors), 300)
	}
	if status == http.StatusGone && env.Maintenance != nil {
		e.Message += fmt.Sprintf(" | Freedcamp maintenance, planned for %d minutes. Wait at least a minute before trying again.", env.Maintenance.Duration)
		if env.Maintenance.Msg != "" {
			e.Message += " " + env.Maintenance.Msg
		}
	}
	// This message comes back both for a resource deleted under our feet
	// and for a missing permission, so say both.
	if strings.Contains(e.Message, "was deleted or you have no access") {
		e.Message += " | the item may have been deleted (maybe at the same time in the web UI) or this account has no access to it"
	}
	return scrubbed(c, e, q)
}

// rateLimitError is the error for a 429 we gave up on. d is how long to
// wait, rounded up to whole seconds in the message.
func rateLimitError(d time.Duration) *Error {
	secs := max(int64((d+time.Second-1)/time.Second), 1)
	return &Error{
		Status:     http.StatusTooManyRequests,
		Message:    fmt.Sprintf("rate limited by Freedcamp, retry in about %d s", secs),
		RetryAfter: d,
	}
}

// retryAfter reads a Retry-After header: seconds or an HTTP date. Zero if
// missing or unreadable.
func retryAfter(h string, now time.Time) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if n, err := strconv.Atoi(h); err == nil {
		return max(time.Duration(n)*time.Second, 0)
	}
	if t, err := http.ParseTime(h); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}

func scrubbed(c *Client, e *Error, q url.Values) *Error {
	e.Message = c.scrub(e.Message, q)
	return e
}

// Get sends a GET and returns the decoded envelope.
func (c *Client) get(ctx context.Context, path string, query url.Values) (*envelope, error) {
	return c.do(ctx, http.MethodGet, path, query, nil, false)
}

// getOnce is get with a single attempt, see do.
func (c *Client) getOnce(ctx context.Context, path string, query url.Values) (*envelope, error) {
	return c.do(ctx, http.MethodGet, path, query, nil, true)
}

func (c *Client) post(ctx context.Context, path string, body any) (*envelope, error) {
	if body == nil {
		body = map[string]any{}
	}
	return c.do(ctx, http.MethodPost, path, nil, body, false)
}

func (c *Client) delete(ctx context.Context, path string) (*envelope, error) {
	return c.do(ctx, http.MethodDelete, path, nil, nil, false)
}

// items decodes data.<key> into a slice. The API sometimes returns a single
// object instead of a one-element array, and an empty array instead of an
// empty object, so both are handled.
func items[T any](env *envelope, key string) ([]T, error) {
	if env == nil || len(env.Data) == 0 {
		return nil, nil
	}
	d := bytes.TrimSpace(env.Data)
	if len(d) == 0 || d[0] != '{' {
		return nil, nil // null, [] or something else: nothing to return
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(d, &m); err != nil {
		return nil, fmt.Errorf("freedcamp: decoding data: %w", err)
	}
	v := bytes.TrimSpace(m[key])
	if len(v) == 0 || string(v) == "null" {
		return nil, nil
	}
	switch v[0] {
	case '[':
		var out []T
		if err := json.Unmarshal(v, &out); err != nil {
			return nil, fmt.Errorf("freedcamp: decoding data.%s: %w", key, err)
		}
		return out, nil
	case '{':
		var one T
		if err := json.Unmarshal(v, &one); err != nil {
			return nil, fmt.Errorf("freedcamp: decoding data.%s: %w", key, err)
		}
		return []T{one}, nil
	}
	return nil, nil
}

// getAll pages through a list endpoint with limit/offset until meta.has_more
// is false. The offset goes up by the page size, not by the number of rows:
// on /tasks the limit counts top-level tasks only and subtasks come along
// with their parent, so a page can hold more than 200 rows.
//
// enough, if not nil, is called after each page and can stop the loop early.
func getAll[T any](ctx context.Context, c *Client, path string, query url.Values, key string, enough func([]T) bool) ([]T, error) {
	var all []T
	for page := 0; page < maxPages; page++ {
		q := cloneValues(query)
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(page*pageSize))
		env, err := c.get(ctx, path, q)
		if err != nil {
			return nil, err
		}
		got, err := items[T](env, key)
		if err != nil {
			return nil, err
		}
		all = append(all, got...)
		if enough != nil && enough(all) {
			return all, nil
		}
		if env.Meta != nil {
			if !env.Meta.HasMore {
				return all, nil
			}
		} else if len(got) < pageSize {
			// No meta (not every endpoint documents it): a short page is
			// the last one.
			return all, nil
		}
		if len(got) == 0 {
			return all, nil
		}
	}
	return nil, fmt.Errorf("freedcamp: %s still had more results after %d pages, giving up", path, maxPages)
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v)+3)
	for k, vals := range v {
		out[k] = append([]string(nil), vals...)
	}
	return out
}

func snippet(b []byte) string {
	return truncate(strings.TrimSpace(string(b)), 300)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// limiter spaces requests out and lets a 429 pause everyone. Callers
// queue up in order and only the head of the queue sleeps, so a caller that
// gives up doesn't leave a reserved slot behind. next is the earliest time
// the next request may go, until is the end of the current pause. blocked
// is set after a 429 we gave up on: until then wait fails without sending.
// changed is closed (and replaced) by pause and block to wake the head.
// strikes counts 429s in a row, from any caller. lastStrike is when the
// last one came, and the count starts over after strikeTTL.
type limiter struct {
	mu         sync.Mutex
	next       time.Time
	until      time.Time
	blocked    time.Time
	strikes    int
	lastStrike time.Time
	strikeTTL  time.Duration
	queue      []chan struct{}
	changed    chan struct{}
	interval   time.Duration
	now        func() time.Time
}

func (l *limiter) wait(ctx context.Context) error {
	turn := make(chan struct{}, 1)
	l.mu.Lock()
	if now := l.now(); now.Before(l.blocked) {
		d := l.blocked.Sub(now)
		l.mu.Unlock()
		return rateLimitError(d)
	}
	l.queue = append(l.queue, turn)
	if len(l.queue) == 1 {
		turn <- struct{}{}
	}
	l.mu.Unlock()
	defer l.leave(turn)

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-turn:
	}

	// We are the head: sleep until the slot is free, and look again
	// whenever a pause or a block starts. slept is where a full sleep
	// ended, so a clock that doesn't move (tests) can't keep us here.
	var slept time.Time
	for {
		l.mu.Lock()
		if err := ctx.Err(); err != nil {
			l.mu.Unlock()
			return err
		}
		now := l.now()
		if now.Before(slept) {
			now = slept
		}
		if now.Before(l.blocked) {
			d := l.blocked.Sub(now)
			l.mu.Unlock()
			return rateLimitError(d)
		}
		at := l.next
		if at.Before(l.until) {
			at = l.until
		}
		if !now.Before(at) {
			l.next = now.Add(l.interval)
			l.mu.Unlock()
			return nil
		}
		if l.changed == nil {
			l.changed = make(chan struct{})
		}
		changed := l.changed
		l.mu.Unlock()

		t := time.NewTimer(at.Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-changed:
			t.Stop()
		case <-t.C:
			slept = at
		}
	}
}

// leave takes turn off the queue and, if it was the head, hands the turn
// to the next caller.
func (l *limiter) leave(turn chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, t := range l.queue {
		if t == turn {
			l.queue = append(l.queue[:i], l.queue[i+1:]...)
			if i == 0 && len(l.queue) > 0 {
				l.queue[0] <- struct{}{}
			}
			return
		}
	}
}

// wake tells the sleeping head that the pause or block changed. Call it
// with mu held.
func (l *limiter) wake() {
	if l.changed != nil {
		close(l.changed)
		l.changed = nil
	}
}

// limited counts a 429 and returns how many came before it in a row. A
// 429 during a block isn't counted: it was sent before the block, and the
// block already covers it.
func (l *limiter) limited() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Before(l.blocked) {
		return 0
	}
	if now.Sub(l.lastStrike) > l.strikeTTL {
		l.strikes = 0
	}
	l.lastStrike = now
	l.strikes++
	return l.strikes - 1
}

// notLimited resets the 429 count after any other response.
func (l *limiter) notLimited() {
	l.mu.Lock()
	l.strikes = 0
	l.mu.Unlock()
}

// block makes every request fail until t without being sent, including
// the ones already waiting. It resets the 429 count, so the first call
// after the block gets the full backoff again.
func (l *limiter) block(t time.Time) {
	l.mu.Lock()
	l.strikes = 0
	if t.After(l.blocked) {
		l.blocked = t
		l.wake()
	}
	l.mu.Unlock()
}

// pause makes every request wait until at least t, including the ones
// already waiting.
func (l *limiter) pause(t time.Time) {
	l.mu.Lock()
	if t.After(l.until) {
		l.until = t
		l.wake()
	}
	l.mu.Unlock()
}
