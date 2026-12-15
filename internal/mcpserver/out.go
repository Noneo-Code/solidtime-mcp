package mcpserver

import (
	"context"
	"math"
	"time"

	"github.com/Noneo-Code/solidtime-mcp/internal/solidtime"
)

// lookup resolves IDs to names during one tool call. Each list is fetched on
// first use; a failed fetch (a role that may not list members, say) leaves
// the names out rather than failing the call.
type lookup struct {
	ctx context.Context
	api *solidtime.API
	org string

	projects map[string]solidtime.Project
	clients  map[string]solidtime.Client
	tags     map[string]solidtime.Tag
	tasks    map[string]solidtime.Task
	members  map[string]solidtime.Member // by member ID and by user ID
}

func (s *server) lookup(ctx context.Context, id *identity) *lookup {
	return &lookup{ctx: ctx, api: s.api, org: id.org()}
}

func index[T any](items []T, err error, keys func(T) []string) map[string]T {
	m := map[string]T{}
	if err != nil {
		return m
	}
	for _, it := range items {
		for _, k := range keys(it) {
			m[k] = it
		}
	}
	return m
}

func (l *lookup) project(id string) (solidtime.Project, bool) {
	if l.projects == nil {
		ps, err := l.api.Projects(l.ctx, l.org, "all")
		l.projects = index(ps, err, func(p solidtime.Project) []string { return []string{p.ID} })
	}
	p, ok := l.projects[id]
	return p, ok
}

func (l *lookup) client(id string) (solidtime.Client, bool) {
	if l.clients == nil {
		cs, err := l.api.Clients(l.ctx, l.org, "all")
		l.clients = index(cs, err, func(c solidtime.Client) []string { return []string{c.ID} })
	}
	c, ok := l.clients[id]
	return c, ok
}

func (l *lookup) tag(id string) (solidtime.Tag, bool) {
	if l.tags == nil {
		ts, err := l.api.Tags(l.ctx, l.org)
		l.tags = index(ts, err, func(t solidtime.Tag) []string { return []string{t.ID} })
	}
	t, ok := l.tags[id]
	return t, ok
}

func (l *lookup) task(id string) (solidtime.Task, bool) {
	if l.tasks == nil {
		ts, err := l.api.Tasks(l.ctx, l.org, "", "all")
		l.tasks = index(ts, err, func(t solidtime.Task) []string { return []string{t.ID} })
	}
	t, ok := l.tasks[id]
	return t, ok
}

// member finds a member by member ID or user ID.
func (l *lookup) member(id string) (solidtime.Member, bool) {
	if l.members == nil {
		ms, err := l.api.Members(l.ctx, l.org)
		l.members = index(ms, err, func(m solidtime.Member) []string { return []string{m.ID, m.UserID} })
	}
	m, ok := l.members[id]
	return m, ok
}

func (l *lookup) projectName(id string) string {
	p, _ := l.project(id)
	return p.Name
}

func (l *lookup) clientName(id string) string {
	c, _ := l.client(id)
	return c.Name
}

// NamedRef is an ID with its name.
type NamedRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// EntryOut is a time entry with its names resolved and its times in UTC and
// in the user's timezone.
type EntryOut struct {
	ID              string     `json:"id"`
	Description     string     `json:"description,omitempty"`
	Start           string     `json:"start" jsonschema:"start, UTC"`
	End             string     `json:"end,omitempty" jsonschema:"end, UTC; absent while the timer runs"`
	StartLocal      string     `json:"start_local" jsonschema:"start in the user's timezone"`
	EndLocal        string     `json:"end_local,omitempty" jsonschema:"end in the user's timezone"`
	Running         bool       `json:"running"`
	DurationSeconds int64      `json:"duration_seconds" jsonschema:"duration so far for a running timer"`
	Duration        string     `json:"duration" jsonschema:"duration as hours and minutes, like 1h30m"`
	Billable        bool       `json:"billable"`
	ProjectID       string     `json:"project_id,omitempty"`
	ProjectName     string     `json:"project_name,omitempty"`
	ClientID        string     `json:"client_id,omitempty"`
	ClientName      string     `json:"client_name,omitempty"`
	TaskID          string     `json:"task_id,omitempty"`
	TaskName        string     `json:"task_name,omitempty"`
	Tags            []NamedRef `json:"tags"`
	UserID          string     `json:"user_id,omitempty"`
	UserName        string     `json:"user_name,omitempty" jsonschema:"set when the entry belongs to another member"`
	Type            string     `json:"type,omitempty" jsonschema:"work or break"`
}

func (s *server) entryOut(e solidtime.TimeEntry, id *identity, l *lookup) EntryOut {
	out := EntryOut{ID: e.ID, Start: e.Start, Billable: e.Billable, Type: e.Type, UserID: e.UserID, Tags: []NamedRef{}}
	if e.Description != nil {
		out.Description = *e.Description
	}
	start, startErr := time.Parse(time.RFC3339, e.Start)
	if startErr == nil {
		out.StartLocal = start.In(id.loc).Format(time.RFC3339)
	}
	if e.End != nil {
		out.End = *e.End
		if end, err := time.Parse(time.RFC3339, *e.End); err == nil {
			out.EndLocal = end.In(id.loc).Format(time.RFC3339)
		}
	} else {
		out.Running = true
	}
	// The API reports a running entry with duration 0, so compute it from start.
	switch {
	case out.Running && startErr == nil:
		out.DurationSeconds = int64(s.now().Sub(start).Seconds())
	case e.Duration != nil:
		out.DurationSeconds = *e.Duration
	}
	out.Duration = formatDuration(out.DurationSeconds)
	if e.ProjectID != nil {
		out.ProjectID = *e.ProjectID
		if p, ok := l.project(*e.ProjectID); ok {
			out.ProjectName = p.Name
			if p.ClientID != nil {
				out.ClientID = *p.ClientID
				out.ClientName = l.clientName(*p.ClientID)
			}
		}
	}
	if e.TaskID != nil {
		out.TaskID = *e.TaskID
		if t, ok := l.task(*e.TaskID); ok {
			out.TaskName = t.Name
		}
	}
	for _, tid := range e.Tags {
		t, _ := l.tag(tid)
		out.Tags = append(out.Tags, NamedRef{ID: tid, Name: t.Name})
	}
	if e.UserID != "" && e.UserID != id.user.ID {
		if m, ok := l.member(e.UserID); ok {
			out.UserName = m.Name
		}
	}
	return out
}

// ProjectOut is a project with its client name.
type ProjectOut struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	ClientID          string `json:"client_id,omitempty"`
	ClientName        string `json:"client_name,omitempty"`
	Color             string `json:"color"`
	IsBillable        bool   `json:"is_billable" jsonschema:"default billable flag of its time entries"`
	BillableRateCents *int64 `json:"billable_rate_cents,omitempty" jsonschema:"hourly rate in cents; absent: the member or organization rate applies"`
	EstimatedSeconds  *int64 `json:"estimated_seconds,omitempty"`
	EstimatedDuration string `json:"estimated_duration,omitempty"`
	SpentSeconds      int64  `json:"spent_seconds" jsonschema:"time tracked on the project by everyone, running timers excluded"`
	SpentDuration     string `json:"spent_duration"`
	IsArchived        bool   `json:"is_archived"`
	IsPublic          bool   `json:"is_public"`
}

func projectOut(p solidtime.Project, l *lookup) ProjectOut {
	out := ProjectOut{ID: p.ID, Name: p.Name, Color: p.Color, IsBillable: p.IsBillable, BillableRateCents: p.BillableRate,
		EstimatedSeconds: p.EstimatedTime, SpentSeconds: p.SpentTime, SpentDuration: formatDuration(p.SpentTime),
		IsArchived: p.IsArchived, IsPublic: p.IsPublic}
	if p.EstimatedTime != nil {
		out.EstimatedDuration = formatDuration(*p.EstimatedTime)
	}
	if p.ClientID != nil {
		out.ClientID = *p.ClientID
		out.ClientName = l.clientName(*p.ClientID)
	}
	return out
}

// ClientOut is a client.
type ClientOut struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsArchived bool   `json:"is_archived"`
}

func clientOut(c solidtime.Client) ClientOut {
	return ClientOut{ID: c.ID, Name: c.Name, IsArchived: c.IsArchived}
}

// TaskOut is a task with its project name.
type TaskOut struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	ProjectID         string `json:"project_id"`
	ProjectName       string `json:"project_name,omitempty"`
	IsDone            bool   `json:"is_done"`
	EstimatedSeconds  *int64 `json:"estimated_seconds,omitempty"`
	EstimatedDuration string `json:"estimated_duration,omitempty"`
	SpentSeconds      int64  `json:"spent_seconds"`
	SpentDuration     string `json:"spent_duration"`
}

func taskOut(t solidtime.Task, l *lookup) TaskOut {
	out := TaskOut{ID: t.ID, Name: t.Name, ProjectID: t.ProjectID, ProjectName: l.projectName(t.ProjectID), IsDone: t.IsDone,
		EstimatedSeconds: t.EstimatedTime, SpentSeconds: t.SpentTime, SpentDuration: formatDuration(t.SpentTime)}
	if t.EstimatedTime != nil {
		out.EstimatedDuration = formatDuration(*t.EstimatedTime)
	}
	return out
}

// MemberOut is a member of the organization.
type MemberOut struct {
	ID                string `json:"id" jsonschema:"member ID, the one member_ids filters take"`
	UserID            string `json:"user_id"`
	Name              string `json:"name"`
	Email             string `json:"email"`
	Role              string `json:"role"`
	BillableRateCents *int64 `json:"billable_rate_cents,omitempty"`
	IsPlaceholder     bool   `json:"is_placeholder" jsonschema:"imported member without a real account"`
}

// hoursToSeconds converts an estimate in hours; 0 clears it (nil).
func hoursToSeconds(h float64) *int64 {
	if h <= 0 {
		return nil
	}
	s := int64(math.Round(h * 3600))
	return &s
}
