package solidtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// recorded is one request seen by the test server.
type recorded struct {
	Method  string
	Path    string
	RawPath string
	Query   url.Values
	Header  http.Header
	Body    map[string]any
}

// testServer answers every request with handler and records it.
func testServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*API, *[]recorded) {
	t.Helper()
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{Method: r.Method, Path: r.URL.Path, RawPath: r.URL.EscapedPath(), Query: r.URL.Query(), Header: r.Header.Clone()}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			if err := json.Unmarshal(b, &rec.Body); err != nil {
				t.Errorf("request body is not a JSON object: %s", b)
			}
		}
		reqs = append(reqs, rec)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/api", "tok", "solidtime-mcp/test"), &reqs
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestNormalizeBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                              DefaultBaseURL,
		"https://app.solidtime.io/api":  "https://app.solidtime.io/api",
		"https://time.example.com":      "https://time.example.com/api",
		"https://time.example.com/":     "https://time.example.com/api",
		"https://time.example.com/api/": "https://time.example.com/api",
	} {
		if got := NormalizeBaseURL(in); got != want {
			t.Errorf("NormalizeBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRequestCarriesTokenAndPath(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"data": map[string]any{"id": "u1", "name": "Val", "timezone": "Europe/Paris"}})
	})
	u, err := c.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "u1" || u.Timezone != "Europe/Paris" {
		t.Fatalf("user = %+v", u)
	}
	r := (*reqs)[0]
	if r.Path != "/api/v1/users/me" {
		t.Errorf("path = %s", r.Path)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer tok" {
		t.Errorf("Authorization = %q", got)
	}
	if got := r.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q", got)
	}
	if got := r.Header.Get("User-Agent"); got != "solidtime-mcp/test" {
		t.Errorf("User-Agent = %q", got)
	}
}

func TestTimeEntriesSendsFiltersUnderTheSpecNames(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{
			"data": []map[string]any{{"id": "e1", "start": "2026-12-01T08:00:00Z", "tags": []string{}}},
			"meta": map[string]any{"total": 42},
		})
	})
	yes := true
	entries, total, err := c.TimeEntries(context.Background(), "org1", TimeEntryQuery{
		EntryFilter: EntryFilter{
			MemberID:   "m1",
			ProjectIDs: []string{"p1", "p2"},
			ClientIDs:  []string{"c1"},
			TaskIDs:    []string{"t1"},
			TagIDs:     []string{"g1"},
			Start:      "2026-12-01T00:00:00Z",
			End:        "2026-12-02T00:00:00Z",
			Billable:   &yes,
		},
		Limit:  10,
		Offset: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 42 || len(entries) != 1 || entries[0].ID != "e1" {
		t.Fatalf("total %d, entries %+v", total, entries)
	}
	r := (*reqs)[0]
	if r.Path != "/api/v1/organizations/org1/time-entries" {
		t.Errorf("path = %s", r.Path)
	}
	want := url.Values{
		"member_id":     {"m1"},
		"project_ids[]": {"p1", "p2"},
		"client_ids[]":  {"c1"},
		"task_ids[]":    {"t1"},
		"tag_ids[]":     {"g1"},
		"start":         {"2026-12-01T00:00:00Z"},
		"end":           {"2026-12-02T00:00:00Z"},
		"billable":      {"true"},
		"limit":         {"10"},
		"offset":        {"20"},
	}
	if got := r.Query.Encode(); got != want.Encode() {
		t.Errorf("query = %s\nwant    %s", got, want.Encode())
	}
}

func TestAggregateSendsGroupsAndParsesTree(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"data": map[string]any{
			"seconds": 7200, "cost": 15000, "grouped_type": "client",
			"grouped_data": []map[string]any{
				{"key": "c1", "seconds": 7200, "cost": 15000, "grouped_type": "project", "grouped_data": []map[string]any{
					{"key": nil, "seconds": 7200, "cost": nil, "grouped_type": nil, "grouped_data": nil},
				}},
			},
		}})
	})
	agg, err := c.Aggregate(context.Background(), "org1", AggregateQuery{
		EntryFilter: EntryFilter{MemberIDs: []string{"m1", "m2"}},
		Group:       "client",
		SubGroup:    "project",
	})
	if err != nil {
		t.Fatal(err)
	}
	if agg.Seconds != 7200 || agg.Cost == nil || *agg.Cost != 15000 || len(agg.GroupedData) != 1 {
		t.Fatalf("aggregate = %+v", agg)
	}
	sub := agg.GroupedData[0].GroupedData[0]
	if sub.Key != nil || sub.Cost != nil || sub.Seconds != 7200 {
		t.Fatalf("sub group = %+v", sub)
	}
	q := (*reqs)[0].Query
	if q.Get("group") != "client" || q.Get("sub_group") != "project" || strings.Join(q["member_ids[]"], ",") != "m1,m2" {
		t.Errorf("query = %s", q.Encode())
	}
	if _, ok := q["member_id"]; ok {
		t.Error("member_id sent although empty")
	}
}

func TestProjectsFollowsEveryPage(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		writeJSON(w, 200, map[string]any{
			"data": []map[string]any{{"id": fmt.Sprintf("p%d", page), "name": "P"}},
			"meta": map[string]any{"current_page": page, "last_page": 3},
		})
	})
	ps, err := c.Projects(context.Background(), "org1", "all")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	if got := strings.Join(ids, ","); got != "p1,p2,p3" {
		t.Fatalf("ids = %s", got)
	}
	if len(*reqs) != 3 || (*reqs)[0].Query.Get("archived") != "all" {
		t.Fatalf("requests = %+v", *reqs)
	}
}

func TestActiveTimeEntryNotFoundIsNil(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 404, map[string]any{"message": "No query results"})
	})
	e, err := c.ActiveTimeEntry(context.Background())
	if err != nil || e != nil {
		t.Fatalf("entry %+v, err %v", e, err)
	}
}

func TestValidationErrorListsFields(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 422, map[string]any{
			"message": "The given data was invalid.",
			"errors":  map[string][]string{"start": {"The start field is required."}},
		})
	})
	_, err := c.CreateTimeEntry(context.Background(), "org1", map[string]any{"member_id": "m1"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 422 {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "start: The start field is required.") {
		t.Errorf("message = %q", err.Error())
	}
}

func TestAPIExceptionKeepsKey(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 400, map[string]any{"error": true, "key": "time_entry_still_running", "message": "Time entry still running"})
	})
	_, err := c.CreateTimeEntry(context.Background(), "org1", map[string]any{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Key != "time_entry_still_running" {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateSendsExplicitNulls(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"data": map[string]any{"id": "e1", "start": "2026-12-01T08:00:00Z"}})
	})
	if _, err := c.UpdateTimeEntry(context.Background(), "org1", "e1", map[string]any{"project_id": nil}); err != nil {
		t.Fatal(err)
	}
	r := (*reqs)[0]
	if r.Method != http.MethodPut || r.Path != "/api/v1/organizations/org1/time-entries/e1" {
		t.Fatalf("%s %s", r.Method, r.Path)
	}
	if v, ok := r.Body["project_id"]; !ok || v != nil {
		t.Errorf("body = %v", r.Body)
	}
}

func TestDeleteAcceptsNoContent(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.DeleteTimeEntry(context.Background(), "org1", "e1"); err != nil {
		t.Fatal(err)
	}
	if r := (*reqs)[0]; r.Method != http.MethodDelete {
		t.Fatalf("method = %s", r.Method)
	}
}

func TestPathSegmentsAreEscaped(t *testing.T) {
	c, reqs := testServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	_ = c.DeleteTimeEntry(context.Background(), "org1", "../users/me")
	if p := (*reqs)[0].RawPath; p != "/api/v1/organizations/org1/time-entries/..%2Fusers%2Fme" {
		t.Fatalf("raw path = %s", p)
	}
}
