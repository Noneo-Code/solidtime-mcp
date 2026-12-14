// Package solidtime is a small client for the solidtime REST API (v1).
package solidtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the hosted solidtime API.
const DefaultBaseURL = "https://app.solidtime.io/api"

// maxPages bounds the pages read by a list call, against a server that keeps
// announcing more.
const maxPages = 200

// API calls the solidtime API with a personal access token.
type API struct {
	baseURL   string
	token     string
	userAgent string
	http      *http.Client
}

// NormalizeBaseURL returns the API base URL for s: the hosted API when s is
// empty, otherwise s without trailing slash and ending in /api, so that the
// instance URL (https://time.example.com) works as well as the API URL.
func NormalizeBaseURL(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return DefaultBaseURL
	}
	if !strings.HasSuffix(s, "/api") {
		s += "/api"
	}
	return s
}

// New returns a client for the API at baseURL (see NormalizeBaseURL).
func New(baseURL, token, userAgent string) *API {
	return &API{
		baseURL:   NormalizeBaseURL(baseURL),
		token:     token,
		userAgent: userAgent,
		http:      &http.Client{Timeout: 30 * time.Second},
	}
}

// APIError is an error response of the API.
type APIError struct {
	Status  int
	Message string
	Key     string              // error key of API exceptions, like time_entry_still_running
	Errors  map[string][]string // validation errors by field
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "solidtime API error %d", e.Status)
	if e.Key != "" {
		fmt.Fprintf(&b, " (%s)", e.Key)
	}
	if e.Message != "" {
		b.WriteString(": " + e.Message)
	}
	if len(e.Errors) > 0 {
		fields := make([]string, 0, len(e.Errors))
		for f := range e.Errors {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		for _, f := range fields {
			fmt.Fprintf(&b, "; %s: %s", f, strings.Join(e.Errors[f], " "))
		}
	}
	switch e.Status {
	case http.StatusUnauthorized:
		b.WriteString(" (check SOLIDTIME_API_TOKEN)")
	case http.StatusForbidden:
		b.WriteString(" (your role in this organization does not allow it)")
	case http.StatusNotFound:
		b.WriteString(" (unknown ID: use the list tools to find valid IDs)")
	}
	return b.String()
}

// EntryFilter holds the time entry filters shared by the list and the
// aggregate endpoints. Start and End are UTC timestamps and both bound the
// start of an entry.
type EntryFilter struct {
	MemberID   string
	MemberIDs  []string
	ProjectIDs []string
	ClientIDs  []string
	TaskIDs    []string
	TagIDs     []string
	Start, End string
	Active     *bool
	Billable   *bool
}

func (f EntryFilter) values() url.Values {
	v := url.Values{}
	if f.MemberID != "" {
		v.Set("member_id", f.MemberID)
	}
	for name, ids := range map[string][]string{
		"member_ids[]":  f.MemberIDs,
		"project_ids[]": f.ProjectIDs,
		"client_ids[]":  f.ClientIDs,
		"task_ids[]":    f.TaskIDs,
		"tag_ids[]":     f.TagIDs,
	} {
		for _, id := range ids {
			v.Add(name, id)
		}
	}
	if f.Start != "" {
		v.Set("start", f.Start)
	}
	if f.End != "" {
		v.Set("end", f.End)
	}
	if f.Active != nil {
		v.Set("active", strconv.FormatBool(*f.Active))
	}
	if f.Billable != nil {
		v.Set("billable", strconv.FormatBool(*f.Billable))
	}
	return v
}

// TimeEntryQuery is a page of time entries.
type TimeEntryQuery struct {
	EntryFilter
	Limit, Offset int
}

// AggregateQuery is an aggregated report request.
type AggregateQuery struct {
	EntryFilter
	Group, SubGroup string
}

// path joins escaped segments under /v1.
func path(segments ...string) string {
	var b strings.Builder
	b.WriteString("/v1")
	for _, s := range segments {
		b.WriteString("/" + url.PathEscape(s))
	}
	return b.String()
}

func orgPath(org string, segments ...string) string {
	return path(append([]string{"organizations", org}, segments...)...)
}

// do sends a request and decodes the JSON response into out (unless nil).
func (c *API) do(ctx context.Context, method, p string, query url.Values, body, out any) error {
	u := c.baseURL + p
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach solidtime at %s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("read solidtime response: %w", err)
	}
	if resp.StatusCode >= 300 {
		return decodeError(resp.StatusCode, raw)
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode solidtime response for %s %s: %w", method, p, err)
	}
	return nil
}

func decodeError(status int, raw []byte) error {
	e := &APIError{Status: status}
	var body struct {
		Message string              `json:"message"`
		Key     string              `json:"key"`
		Errors  map[string][]string `json:"errors"`
	}
	if json.Unmarshal(raw, &body) == nil {
		e.Message, e.Key, e.Errors = body.Message, body.Key, body.Errors
	} else {
		e.Message = strings.TrimSpace(string(raw))
		if len(e.Message) > 300 {
			e.Message = e.Message[:300] + "…"
		}
	}
	return e
}

// IsNotFound reports whether err is a 404 response.
func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

type envelope[T any] struct {
	Data T `json:"data"`
}

func get[T any](ctx context.Context, c *API, p string, query url.Values) (T, error) {
	var out envelope[T]
	err := c.do(ctx, http.MethodGet, p, query, nil, &out)
	return out.Data, err
}

func send[T any](ctx context.Context, c *API, method, p string, body any) (T, error) {
	var out envelope[T]
	err := c.do(ctx, method, p, nil, body, &out)
	return out.Data, err
}

// list reads every page of a paginated collection.
func list[T any](ctx context.Context, c *API, p string, query url.Values) ([]T, error) {
	all := []T{}
	for page := 1; page <= maxPages; page++ {
		q := url.Values{}
		for k, v := range query {
			q[k] = v
		}
		q.Set("page", strconv.Itoa(page))
		var out struct {
			Data []T `json:"data"`
			Meta struct {
				CurrentPage int `json:"current_page"`
				LastPage    int `json:"last_page"`
			} `json:"meta"`
		}
		if err := c.do(ctx, http.MethodGet, p, q, nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Data...)
		if len(out.Data) == 0 || out.Meta.LastPage <= page {
			return all, nil
		}
	}
	return all, nil
}

// Me returns the authenticated user.
func (c *API) Me(ctx context.Context) (User, error) {
	return get[User](ctx, c, path("users", "me"), nil)
}

// Memberships returns the user's organization memberships.
func (c *API) Memberships(ctx context.Context) ([]Membership, error) {
	return get[[]Membership](ctx, c, path("users", "me", "memberships"), nil)
}

// ActiveTimeEntry returns the user's running time entry, or nil.
func (c *API) ActiveTimeEntry(ctx context.Context) (*TimeEntry, error) {
	e, err := get[TimeEntry](ctx, c, path("users", "me", "time-entries", "active"), nil)
	if IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// TimeEntries returns a page of time entries and the total number of matches.
func (c *API) TimeEntries(ctx context.Context, org string, q TimeEntryQuery) ([]TimeEntry, int, error) {
	v := q.values()
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Offset > 0 {
		v.Set("offset", strconv.Itoa(q.Offset))
	}
	var out struct {
		Data []TimeEntry `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := c.do(ctx, http.MethodGet, orgPath(org, "time-entries"), v, nil, &out); err != nil {
		return nil, 0, err
	}
	return out.Data, out.Meta.Total, nil
}

// CreateTimeEntry creates a time entry from body (TimeEntryStoreRequest).
func (c *API) CreateTimeEntry(ctx context.Context, org string, body map[string]any) (TimeEntry, error) {
	return send[TimeEntry](ctx, c, http.MethodPost, orgPath(org, "time-entries"), body)
}

// UpdateTimeEntry updates a time entry; a nil value in fields clears it.
func (c *API) UpdateTimeEntry(ctx context.Context, org, id string, fields map[string]any) (TimeEntry, error) {
	return send[TimeEntry](ctx, c, http.MethodPut, orgPath(org, "time-entries", id), fields)
}

// DeleteTimeEntry deletes a time entry.
func (c *API) DeleteTimeEntry(ctx context.Context, org, id string) error {
	return c.do(ctx, http.MethodDelete, orgPath(org, "time-entries", id), nil, nil, nil)
}

// Aggregate returns an aggregated report.
func (c *API) Aggregate(ctx context.Context, org string, q AggregateQuery) (Aggregate, error) {
	v := q.values()
	if q.Group != "" {
		v.Set("group", q.Group)
	}
	if q.SubGroup != "" {
		v.Set("sub_group", q.SubGroup)
	}
	return get[Aggregate](ctx, c, orgPath(org, "time-entries", "aggregate"), v)
}

// Members returns every member of the organization.
func (c *API) Members(ctx context.Context, org string) ([]Member, error) {
	return list[Member](ctx, c, orgPath(org, "members"), nil)
}

// Projects returns every project; archived is "true", "false" or "all".
func (c *API) Projects(ctx context.Context, org, archived string) ([]Project, error) {
	return list[Project](ctx, c, orgPath(org, "projects"), optional("archived", archived))
}

// Project returns one project.
func (c *API) Project(ctx context.Context, org, id string) (Project, error) {
	return get[Project](ctx, c, orgPath(org, "projects", id), nil)
}

// CreateProject creates a project from body (ProjectStoreRequest).
func (c *API) CreateProject(ctx context.Context, org string, body map[string]any) (Project, error) {
	return send[Project](ctx, c, http.MethodPost, orgPath(org, "projects"), body)
}

// UpdateProject replaces a project's fields with body (ProjectUpdateRequest).
func (c *API) UpdateProject(ctx context.Context, org, id string, body map[string]any) (Project, error) {
	return send[Project](ctx, c, http.MethodPut, orgPath(org, "projects", id), body)
}

// Clients returns every client; archived is "true", "false" or "all".
func (c *API) Clients(ctx context.Context, org, archived string) ([]Client, error) {
	return list[Client](ctx, c, orgPath(org, "clients"), optional("archived", archived))
}

// CreateClient creates a client.
func (c *API) CreateClient(ctx context.Context, org string, body map[string]any) (Client, error) {
	return send[Client](ctx, c, http.MethodPost, orgPath(org, "clients"), body)
}

// UpdateClient replaces a client's fields with body (ClientUpdateRequest).
func (c *API) UpdateClient(ctx context.Context, org, id string, body map[string]any) (Client, error) {
	return send[Client](ctx, c, http.MethodPut, orgPath(org, "clients", id), body)
}

// Tags returns every tag.
func (c *API) Tags(ctx context.Context, org string) ([]Tag, error) {
	return list[Tag](ctx, c, orgPath(org, "tags"), nil)
}

// CreateTag creates a tag.
func (c *API) CreateTag(ctx context.Context, org string, body map[string]any) (Tag, error) {
	return send[Tag](ctx, c, http.MethodPost, orgPath(org, "tags"), body)
}

// Tasks returns every task, of one project when projectID is set; done is
// "true", "false" or "all".
func (c *API) Tasks(ctx context.Context, org, projectID, done string) ([]Task, error) {
	q := optional("done", done)
	if projectID != "" {
		q.Set("project_id", projectID)
	}
	return list[Task](ctx, c, orgPath(org, "tasks"), q)
}

// CreateTask creates a task from body (TaskStoreRequest).
func (c *API) CreateTask(ctx context.Context, org string, body map[string]any) (Task, error) {
	return send[Task](ctx, c, http.MethodPost, orgPath(org, "tasks"), body)
}

// UpdateTask replaces a task's fields with body (TaskUpdateRequest).
func (c *API) UpdateTask(ctx context.Context, org, id string, body map[string]any) (Task, error) {
	return send[Task](ctx, c, http.MethodPut, orgPath(org, "tasks", id), body)
}

func optional(key, value string) url.Values {
	v := url.Values{}
	if value != "" {
		v.Set(key, value)
	}
	return v
}
