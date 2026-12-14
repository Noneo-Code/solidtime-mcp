package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Noneo-Code/solidtime-mcp/internal/solidtime"
)

type obj = map[string]any

// request is one request the fake API received.
type request struct {
	Method string
	Path   string
	Query  url.Values
	Body   obj
}

// fakeAPI is an in-memory solidtime API holding just enough state for the
// tool tests. Writes echo the request body merged into the stored record.
type fakeAPI struct {
	t  *testing.T
	mu sync.Mutex

	user        obj
	memberships []obj
	members     []obj
	projects    []obj
	clients     []obj
	tags        []obj
	tasks       []obj
	entries     []obj
	total       int
	aggregate   obj
	active      obj            // nil: no running timer (404)
	fail        map[string]int // "METHOD /path" -> status, answered with a validation error

	reqs []request
}

func newFake(t *testing.T) *fakeAPI {
	return &fakeAPI{
		t:    t,
		user: obj{"id": "u1", "name": "Val", "email": "val@example.com", "timezone": "Europe/Paris", "week_start": "monday"},
		memberships: []obj{
			{"id": "m1", "role": "owner", "organization": obj{"id": "org1", "name": "Noneo", "currency": "EUR"}},
		},
		members: []obj{
			{"id": "m1", "user_id": "u1", "name": "Val", "email": "val@example.com", "role": "owner", "billable_rate": 8000},
			{"id": "m2", "user_id": "u2", "name": "Morty", "email": "morty@example.com", "role": "employee", "billable_rate": nil},
		},
		projects: []obj{
			{"id": "p1", "name": "Site vitrine", "color": "#ef5350", "client_id": "c1", "is_archived": false, "billable_rate": 8000,
				"is_billable": true, "estimated_time": 36000, "spent_time": 5400, "is_public": false},
			{"id": "p2", "name": "Interne", "color": "#42a5f5", "client_id": nil, "is_archived": false, "billable_rate": nil,
				"is_billable": false, "estimated_time": nil, "spent_time": 0, "is_public": true},
		},
		clients: []obj{{"id": "c1", "name": "ACME", "is_archived": false}},
		tags:    []obj{{"id": "g1", "name": "dev"}},
		tasks:   []obj{{"id": "t1", "name": "Maquette", "is_done": false, "project_id": "p1", "estimated_time": nil, "spent_time": 0}},
		fail:    map[string]int{},
	}
}

var (
	reCollection = regexp.MustCompile(`^/api/v1/organizations/org[0-9]+/(time-entries|projects|clients|tags|tasks|members)$`)
	reItem       = regexp.MustCompile(`^/api/v1/organizations/org[0-9]+/(time-entries|projects|clients|tags|tasks)/([^/]+)$`)
)

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	req := request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()}
	if b, _ := io.ReadAll(r.Body); len(b) > 0 {
		if err := json.Unmarshal(b, &req.Body); err != nil {
			f.t.Errorf("body is not a JSON object: %s", b)
		}
	}
	f.reqs = append(f.reqs, req)
	if r.Header.Get("Authorization") != "Bearer tok" {
		reply(w, 401, obj{"message": "Unauthenticated."})
		return
	}
	if status, ok := f.fail[r.Method+" "+r.URL.Path]; ok {
		reply(w, status, obj{"message": "The given data was invalid.", "errors": obj{"name": []string{"The name has already been taken."}}})
		return
	}
	p := r.URL.Path
	switch {
	case p == "/api/v1/users/me":
		reply(w, 200, obj{"data": f.user})
	case p == "/api/v1/users/me/memberships":
		reply(w, 200, obj{"data": f.memberships})
	case p == "/api/v1/users/me/time-entries/active":
		if f.active == nil {
			reply(w, 404, obj{"message": "No query results"})
			return
		}
		reply(w, 200, obj{"data": f.active})
	case p == "/api/v1/organizations/org1/time-entries/aggregate":
		reply(w, 200, obj{"data": f.aggregate})
	case reCollection.MatchString(p) && r.Method == http.MethodGet:
		kind := reCollection.FindStringSubmatch(p)[1]
		if kind == "time-entries" {
			reply(w, 200, obj{"data": f.entries, "meta": obj{"total": f.total}})
			return
		}
		reply(w, 200, obj{"data": f.collection(kind), "meta": obj{"current_page": 1, "last_page": 1}})
	case reCollection.MatchString(p) && r.Method == http.MethodPost:
		rec := maps.Clone(req.Body)
		rec["id"] = "new"
		reply(w, 201, obj{"data": rec})
	case reItem.MatchString(p):
		m := reItem.FindStringSubmatch(p)
		var current obj
		for _, rec := range f.collection(m[1]) {
			if rec["id"] == m[2] {
				current = rec
			}
		}
		if f.active != nil && f.active["id"] == m[2] {
			current = f.active
		}
		if current == nil {
			reply(w, 404, obj{"message": "Not found"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			reply(w, 200, obj{"data": current})
		case http.MethodPut:
			rec := maps.Clone(current)
			maps.Copy(rec, req.Body)
			reply(w, 200, obj{"data": rec})
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		f.t.Errorf("fake API: unexpected %s %s", r.Method, p)
		reply(w, 404, obj{"message": "unexpected"})
	}
}

func (f *fakeAPI) collection(kind string) []obj {
	switch kind {
	case "time-entries":
		return f.entries
	case "projects":
		return f.projects
	case "clients":
		return f.clients
	case "tags":
		return f.tags
	case "tasks":
		return f.tasks
	case "members":
		return f.members
	}
	return nil
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// requests returns the requests matching method and path.
func (f *fakeAPI) requests(method, path string) []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []request
	for _, r := range f.reqs {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}

// only returns the single request matching method and path.
func (f *fakeAPI) only(method, path string) request {
	f.t.Helper()
	rs := f.requests(method, path)
	if len(rs) != 1 {
		f.t.Fatalf("%d requests %s %s, want 1", len(rs), method, path)
	}
	return rs[0]
}

// fixedNow is the clock of the tests: 2026-12-14 10:00 in Paris.
var fixedNow = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

// connect serves the MCP server over the fake API and returns a client session.
func connect(t *testing.T, f *fakeAPI, opts Options) *mcp.ClientSession {
	t.Helper()
	api := httptest.NewServer(f)
	t.Cleanup(api.Close)
	if opts.Now == nil {
		opts.Now = func() time.Time { return fixedNow }
	}
	srv := New(solidtime.New(api.URL, "tok", "test"), opts)
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call runs a tool that must succeed and decodes its JSON output.
func call(t *testing.T, cs *mcp.ClientSession, name string, args obj) obj {
	t.Helper()
	res := callRaw(t, cs, name, args)
	if res.IsError {
		t.Fatalf("%s failed: %s", name, text(res))
	}
	var out obj
	if err := json.Unmarshal([]byte(text(res)), &out); err != nil {
		t.Fatalf("%s: output is not JSON: %s", name, text(res))
	}
	return out
}

// callErr runs a tool that must fail and returns its error text.
func callErr(t *testing.T, cs *mcp.ClientSession, name string, args obj) string {
	t.Helper()
	res := callRaw(t, cs, name, args)
	if !res.IsError {
		t.Fatalf("%s succeeded, want an error: %s", name, text(res))
	}
	return text(res)
}

func callRaw(t *testing.T, cs *mcp.ClientSession, name string, args obj) *mcp.CallToolResult {
	t.Helper()
	if args == nil {
		args = obj{}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// at walks a decoded JSON value: keys for objects, ints for arrays.
func at(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("at %v: not an object: %v", path, v)
			}
			v = m[k]
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				t.Fatalf("at %v: not an array of %d+ items: %v", path, k+1, v)
			}
			v = a[k]
		}
	}
	return v
}
