package freedcamp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI is a tiny stand-in for the Freedcamp API. Handlers are keyed by
// "METHOD path" (path without /api/v1 and without the query). Every request
// is recorded so tests can check what was sent.
type fakeAPI struct {
	t        *testing.T
	mu       sync.Mutex
	handlers map[string]func(r *recorded) (int, any)
	requests []*recorded
	srv      *httptest.Server
}

type recorded struct {
	Method string
	Path   string
	Query  url.Values
	Body   map[string]any
	Header http.Header
}

func newFake(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{t: t, handlers: map[string]func(*recorded) (int, any){}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	rec := &recorded{Method: r.Method, Path: strings.TrimPrefix(r.URL.Path, "/api/v1/"), Query: r.URL.Query(), Header: r.Header}
	if b, _ := io.ReadAll(r.Body); len(b) > 0 {
		if err := json.Unmarshal(b, &rec.Body); err != nil {
			f.t.Errorf("request body is not JSON: %s", b)
		}
	}
	f.mu.Lock()
	f.requests = append(f.requests, rec)
	h := f.handlers[r.Method+" "+rec.Path]
	f.mu.Unlock()
	if h == nil {
		f.t.Errorf("unexpected request %s %s", r.Method, rec.Path)
		w.WriteHeader(404)
		w.Write([]byte(`{"http_code":404,"msg":"Unknown method","error_id":0,"data":{}}`))
		return
	}
	status, body := h(rec)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	switch b := body.(type) {
	case string:
		w.Write([]byte(b))
	case []byte:
		w.Write(b)
	default:
		json.NewEncoder(w).Encode(b)
	}
}

func (f *fakeAPI) on(key string, h func(r *recorded) (int, any)) {
	f.mu.Lock()
	f.handlers[key] = h
	f.mu.Unlock()
}

// json answers with a fixed body.
func (f *fakeAPI) json(key string, body any) {
	f.on(key, func(*recorded) (int, any) { return 200, body })
}

func (f *fakeAPI) calls(key string) []*recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*recorded
	for _, r := range f.requests {
		if r.Method+" "+r.Path == key {
			out = append(out, r)
		}
	}
	return out
}

func (f *fakeAPI) client(t *testing.T) *Client {
	t.Helper()
	c, err := New(Config{
		APIKey:      "test-key-123",
		APISecret:   "test-secret-456",
		BaseURL:     f.srv.URL + "/api/v1",
		MinInterval: time.Millisecond,
		Backoff:     []time.Duration{time.Millisecond, time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ok wraps data in the response envelope.
func ok(data any) map[string]any {
	return map[string]any{"http_code": 200, "msg": "OK", "error_id": 0, "data": data}
}

func okMore(data any, hasMore bool) map[string]any {
	m := ok(data)
	m["meta"] = map[string]any{"has_more": hasMore}
	return m
}

// fixture loads testdata/<name>.json. The fixtures are built from the
// examples in the public API docs, not recorded from the live API.
func fixture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}
