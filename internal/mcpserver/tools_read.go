package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Noneo-Code/solidtime-mcp/internal/solidtime"
)

const (
	defaultEntryLimit = 100
	maxEntryLimit     = 500
)

// groupTypes are the aggregation dimensions of time_report.
var groupTypes = []string{"day", "week", "month", "year", "user", "project", "task", "client", "billable", "description", "tag", "type"}

func (s *server) addReadTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "whoami", Annotations: annRead,
		Description: "Show the solidtime user behind the token (name, email, timezone, week start), the organization in use " +
			"with its currency, the user's member ID and role there, the other organizations, and the current local time. " +
			"Call it first to know the user's timezone and today's date."}, s.whoami)
	mcp.AddTool(srv, &mcp.Tool{Name: "get_active_timer", Annotations: annRead,
		Description: "Show the user's running timer, if any, with its duration so far."}, s.activeTimer)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_time_entries", Annotations: annRead,
		Description: "List time entries, newest first, with project, client, task and tag names resolved. " +
			"Only the user's own entries unless all_members or member_ids is set. start and end both bound the entry's start time. " +
			"Paginated: total is the real number of matches, has_more tells whether to fetch the next page with offset. " +
			"For totals use time_report instead."}, s.listTimeEntries)
	mcp.AddTool(srv, &mcp.Tool{Name: "time_report", Annotations: annRead,
		Description: "Total tracked time and cost of the matching entries, optionally grouped by one dimension and sub-grouped by a second " +
			"(day, week, month, year, user, project, task, client, billable, description, tag, type), with names resolved. " +
			"Only the user's own time unless all_members or member_ids is set. " +
			"Example: billable hours per client last month: group_by=client, billable=true, start and end set. Costs are cents."}, s.timeReport)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_projects", Annotations: annRead,
		Description: "List the organization's projects with their client, billable settings, estimate and time spent (by everyone). " +
			"Active ones by default."}, s.listProjects)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_clients", Annotations: annRead,
		Description: "List the organization's clients, active ones by default."}, s.listClients)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_tags", Annotations: annRead,
		Description: "List the organization's time entry tags."}, s.listTags)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_tasks", Annotations: annRead,
		Description: "List tasks, of one project or of all, open ones by default, with their estimate and time spent."}, s.listTasks)
	mcp.AddTool(srv, &mcp.Tool{Name: "list_members", Annotations: annRead,
		Description: "List the organization's members with their member ID (for member_ids filters), role and hourly rate. " +
			"Depending on the user's role this may be refused."}, s.listMembers)
}

type emptyIn struct{}

// UserOut is the authenticated user.
type UserOut struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Timezone  string `json:"timezone"`
	WeekStart string `json:"week_start"`
}

// OrgOut is an organization.
type OrgOut struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Currency string `json:"currency,omitempty"`
	Role     string `json:"role,omitempty"`
}

type whoamiOut struct {
	User               UserOut  `json:"user"`
	Organization       OrgOut   `json:"organization"`
	MemberID           string   `json:"member_id" jsonschema:"the user's member ID in this organization (not the user ID)"`
	Role               string   `json:"role"`
	OtherOrganizations []OrgOut `json:"other_organizations" jsonschema:"other organizations of the user; SOLIDTIME_ORGANIZATION_ID selects one"`
	NowLocal           string   `json:"now_local" jsonschema:"current time in the user's timezone"`
}

func (s *server) whoami(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, whoamiOut, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, whoamiOut{}, err
	}
	u, o := id.user, id.member.Organization
	out := whoamiOut{
		User:               UserOut{ID: u.ID, Name: u.Name, Email: u.Email, Timezone: id.loc.String(), WeekStart: u.WeekStart},
		Organization:       OrgOut{ID: o.ID, Name: o.Name, Currency: o.Currency},
		MemberID:           id.member.ID,
		Role:               id.member.Role,
		OtherOrganizations: []OrgOut{},
		NowLocal:           s.now().In(id.loc).Format(time.RFC3339),
	}
	for _, m := range id.others {
		out.OtherOrganizations = append(out.OtherOrganizations, OrgOut{ID: m.Organization.ID, Name: m.Organization.Name, Role: m.Role})
	}
	return nil, out, nil
}

type activeOut struct {
	Running bool      `json:"running"`
	Entry   *EntryOut `json:"entry,omitempty"`
}

func (s *server) activeTimer(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, activeOut, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, activeOut{}, err
	}
	e, err := s.api.ActiveTimeEntry(ctx)
	if err != nil || e == nil {
		return nil, activeOut{}, err
	}
	out := s.entryOut(*e, id, s.lookup(ctx, id))
	return nil, activeOut{Running: true, Entry: &out}, nil
}

// FilterIn holds the time entry filters of list_time_entries and time_report.
type FilterIn struct {
	Start      string   `json:"start,omitempty" jsonschema:"entries starting at or after: YYYY-MM-DD (start of that day in the user's timezone), YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
	End        string   `json:"end,omitempty" jsonschema:"entries starting before: YYYY-MM-DD (that day included), YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
	ProjectIDs []string `json:"project_ids,omitempty" jsonschema:"only these projects (IDs from list_projects)"`
	ClientIDs  []string `json:"client_ids,omitempty" jsonschema:"only these clients (IDs from list_clients)"`
	TaskIDs    []string `json:"task_ids,omitempty" jsonschema:"only these tasks (IDs from list_tasks)"`
	TagIDs     []string `json:"tag_ids,omitempty" jsonschema:"only entries with one of these tags (IDs from list_tags)"`
	Billable   *bool    `json:"billable,omitempty" jsonschema:"only billable (true) or non-billable (false) entries"`
	AllMembers bool     `json:"all_members,omitempty" jsonschema:"include every member's entries, not only the user's (owners, admins and managers)"`
	MemberIDs  []string `json:"member_ids,omitempty" jsonschema:"only these members (member IDs from list_members); overrides all_members"`
}

// filter builds the API filter; scope describes whose entries it covers.
func (in FilterIn) filter(id *identity) (f solidtime.EntryFilter, scope string, err error) {
	f = solidtime.EntryFilter{ProjectIDs: in.ProjectIDs, ClientIDs: in.ClientIDs, TaskIDs: in.TaskIDs, TagIDs: in.TagIDs, Billable: in.Billable}
	switch {
	case len(in.MemberIDs) > 0:
		f.MemberIDs, scope = in.MemberIDs, "members "+strings.Join(in.MemberIDs, ", ")
	case in.AllMembers:
		scope = "all members"
	default:
		f.MemberID, scope = id.member.ID, "own entries"
	}
	if in.Start != "" {
		t, err := parseRangeStart(in.Start, id.loc)
		if err != nil {
			return f, "", fmt.Errorf("start: %w", err)
		}
		f.Start = utc(t)
	}
	if in.End != "" {
		t, err := parseRangeEnd(in.End, id.loc)
		if err != nil {
			return f, "", fmt.Errorf("end: %w", err)
		}
		f.End = utc(t)
	}
	if f.Start != "" && f.End != "" && f.End <= f.Start {
		return f, "", fmt.Errorf("end (%s) must be after start (%s)", f.End, f.Start)
	}
	return f, scope, nil
}

type listEntriesIn struct {
	FilterIn
	Running *bool `json:"running,omitempty" jsonschema:"only the running timer (true) or only finished entries (false)"`
	Limit   int   `json:"limit,omitempty" jsonschema:"page size, default 100, max 500"`
	Offset  int   `json:"offset,omitempty" jsonschema:"entries to skip, for the next page"`
}

type listEntriesOut struct {
	Scope    string     `json:"scope" jsonschema:"whose entries are listed"`
	Timezone string     `json:"timezone" jsonschema:"timezone of the *_local fields"`
	Total    int        `json:"total" jsonschema:"number of matching entries, all pages"`
	Offset   int        `json:"offset"`
	Count    int        `json:"count" jsonschema:"entries on this page"`
	HasMore  bool       `json:"has_more"`
	Entries  []EntryOut `json:"entries"`
}

func (s *server) listTimeEntries(ctx context.Context, _ *mcp.CallToolRequest, in listEntriesIn) (*mcp.CallToolResult, listEntriesOut, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, listEntriesOut{}, err
	}
	f, scope, err := in.filter(id)
	if err != nil {
		return nil, listEntriesOut{}, err
	}
	f.Active = in.Running
	limit := in.Limit
	if limit <= 0 {
		limit = defaultEntryLimit
	}
	limit = min(limit, maxEntryLimit)
	offset := max(in.Offset, 0)
	entries, total, err := s.api.TimeEntries(ctx, id.org(), solidtime.TimeEntryQuery{EntryFilter: f, Limit: limit, Offset: offset})
	if err != nil {
		return nil, listEntriesOut{}, err
	}
	l := s.lookup(ctx, id)
	out := listEntriesOut{Scope: scope, Timezone: id.loc.String(), Total: total, Offset: offset, Count: len(entries),
		HasMore: offset+len(entries) < total, Entries: make([]EntryOut, 0, len(entries))}
	for _, e := range entries {
		out.Entries = append(out.Entries, s.entryOut(e, id, l))
	}
	return nil, out, nil
}

type reportIn struct {
	FilterIn
	GroupBy    string `json:"group_by,omitempty" jsonschema:"first grouping: day, week, month, year, user, project, task, client, billable, description, tag or type; empty for the grand total only"`
	SubGroupBy string `json:"sub_group_by,omitempty" jsonschema:"second grouping inside each group, same values as group_by"`
}

// ReportGroup is one group of a report.
type ReportGroup struct {
	Key       *string          `json:"key" jsonschema:"group value: an ID, a date or a flag; null for none (no project, say)"`
	Name      string           `json:"name,omitempty" jsonschema:"readable name of the key"`
	Seconds   int64            `json:"seconds"`
	Duration  string           `json:"duration"`
	CostCents *int64           `json:"cost_cents,omitempty"`
	Groups    []ReportSubGroup `json:"groups,omitempty" jsonschema:"sub-groups, with sub_group_by"`
}

// ReportSubGroup is one sub-group of a report group.
type ReportSubGroup struct {
	Key       *string `json:"key"`
	Name      string  `json:"name,omitempty"`
	Seconds   int64   `json:"seconds"`
	Duration  string  `json:"duration"`
	CostCents *int64  `json:"cost_cents,omitempty"`
}

type reportOut struct {
	Scope          string        `json:"scope" jsonschema:"whose time is counted"`
	Start          string        `json:"start,omitempty" jsonschema:"UTC lower bound used"`
	End            string        `json:"end,omitempty" jsonschema:"UTC upper bound used"`
	GroupBy        string        `json:"group_by,omitempty"`
	SubGroupBy     string        `json:"sub_group_by,omitempty"`
	Currency       string        `json:"currency"`
	TotalSeconds   int64         `json:"total_seconds"`
	TotalDuration  string        `json:"total_duration"`
	TotalCostCents *int64        `json:"total_cost_cents,omitempty"`
	Groups         []ReportGroup `json:"groups"`
}

func (s *server) timeReport(ctx context.Context, _ *mcp.CallToolRequest, in reportIn) (*mcp.CallToolResult, reportOut, error) {
	for _, g := range []struct{ name, value string }{{"group_by", in.GroupBy}, {"sub_group_by", in.SubGroupBy}} {
		if g.value != "" && !slices.Contains(groupTypes, g.value) {
			return nil, reportOut{}, fmt.Errorf("%s %q: use one of %s", g.name, g.value, strings.Join(groupTypes, ", "))
		}
	}
	if in.SubGroupBy != "" && in.GroupBy == "" {
		return nil, reportOut{}, fmt.Errorf("sub_group_by needs group_by")
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, reportOut{}, err
	}
	f, scope, err := in.filter(id)
	if err != nil {
		return nil, reportOut{}, err
	}
	agg, err := s.api.Aggregate(ctx, id.org(), solidtime.AggregateQuery{EntryFilter: f, Group: in.GroupBy, SubGroup: in.SubGroupBy})
	if err != nil {
		return nil, reportOut{}, err
	}
	l := s.lookup(ctx, id)
	out := reportOut{Scope: scope, Start: f.Start, End: f.End, GroupBy: in.GroupBy, SubGroupBy: in.SubGroupBy,
		Currency: id.member.Organization.Currency, TotalSeconds: agg.Seconds, TotalDuration: formatDuration(agg.Seconds),
		TotalCostCents: agg.Cost, Groups: []ReportGroup{}}
	for _, g := range agg.GroupedData {
		rg := ReportGroup{Key: g.Key, Name: l.groupName(in.GroupBy, g.Key), Seconds: g.Seconds, Duration: formatDuration(g.Seconds), CostCents: g.Cost}
		for _, sg := range g.GroupedData {
			rg.Groups = append(rg.Groups, ReportSubGroup{Key: sg.Key, Name: l.groupName(in.SubGroupBy, sg.Key),
				Seconds: sg.Seconds, Duration: formatDuration(sg.Seconds), CostCents: sg.Cost})
		}
		out.Groups = append(out.Groups, rg)
	}
	return nil, out, nil
}

// groupName gives a readable name to a report key.
func (l *lookup) groupName(groupType string, key *string) string {
	if key == nil || *key == "" {
		return "(none)"
	}
	k := *key
	switch groupType {
	case "project":
		return l.projectName(k)
	case "client":
		return l.clientName(k)
	case "task":
		t, _ := l.task(k)
		return t.Name
	case "tag":
		t, _ := l.tag(k)
		return t.Name
	case "user":
		m, _ := l.member(k)
		return m.Name
	case "billable":
		switch k {
		case "1", "true":
			return "billable"
		case "0", "false":
			return "non-billable"
		}
	}
	return k
}

type archivedIn struct {
	Archived string `json:"archived,omitempty" jsonschema:"false (default: active only), true (archived only) or all"`
}

func archivedValue(v string) (string, error) {
	switch v {
	case "":
		return "false", nil
	case "true", "false", "all":
		return v, nil
	}
	return "", fmt.Errorf("archived %q: use true, false or all", v)
}

type listProjectsIn struct {
	archivedIn
	ClientID string `json:"client_id,omitempty" jsonschema:"only this client's projects"`
	Search   string `json:"search,omitempty" jsonschema:"only projects whose name contains this text (case ignored)"`
}

type listProjectsOut struct {
	Count    int          `json:"count"`
	Projects []ProjectOut `json:"projects"`
}

func (s *server) listProjects(ctx context.Context, _ *mcp.CallToolRequest, in listProjectsIn) (*mcp.CallToolResult, listProjectsOut, error) {
	archived, err := archivedValue(in.Archived)
	if err != nil {
		return nil, listProjectsOut{}, err
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, listProjectsOut{}, err
	}
	ps, err := s.api.Projects(ctx, id.org(), archived)
	if err != nil {
		return nil, listProjectsOut{}, err
	}
	l := s.lookup(ctx, id)
	out := listProjectsOut{Projects: []ProjectOut{}}
	search := strings.ToLower(in.Search)
	for _, p := range ps {
		if in.ClientID != "" && (p.ClientID == nil || *p.ClientID != in.ClientID) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(p.Name), search) {
			continue
		}
		out.Projects = append(out.Projects, projectOut(p, l))
	}
	out.Count = len(out.Projects)
	return nil, out, nil
}

type listClientsOut struct {
	Count   int         `json:"count"`
	Clients []ClientOut `json:"clients"`
}

func (s *server) listClients(ctx context.Context, _ *mcp.CallToolRequest, in archivedIn) (*mcp.CallToolResult, listClientsOut, error) {
	archived, err := archivedValue(in.Archived)
	if err != nil {
		return nil, listClientsOut{}, err
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, listClientsOut{}, err
	}
	cs, err := s.api.Clients(ctx, id.org(), archived)
	if err != nil {
		return nil, listClientsOut{}, err
	}
	out := listClientsOut{Count: len(cs), Clients: make([]ClientOut, 0, len(cs))}
	for _, c := range cs {
		out.Clients = append(out.Clients, clientOut(c))
	}
	return nil, out, nil
}

type listTagsOut struct {
	Count int        `json:"count"`
	Tags  []NamedRef `json:"tags"`
}

func (s *server) listTags(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, listTagsOut, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, listTagsOut{}, err
	}
	ts, err := s.api.Tags(ctx, id.org())
	if err != nil {
		return nil, listTagsOut{}, err
	}
	out := listTagsOut{Count: len(ts), Tags: make([]NamedRef, 0, len(ts))}
	for _, t := range ts {
		out.Tags = append(out.Tags, NamedRef{ID: t.ID, Name: t.Name})
	}
	return nil, out, nil
}

type listTasksIn struct {
	ProjectID string `json:"project_id,omitempty" jsonschema:"only this project's tasks"`
	Done      string `json:"done,omitempty" jsonschema:"false (default: open tasks), true (done tasks) or all"`
}

type listTasksOut struct {
	Count int       `json:"count"`
	Tasks []TaskOut `json:"tasks"`
}

func (s *server) listTasks(ctx context.Context, _ *mcp.CallToolRequest, in listTasksIn) (*mcp.CallToolResult, listTasksOut, error) {
	done := in.Done
	switch done {
	case "":
		done = "false"
	case "true", "false", "all":
	default:
		return nil, listTasksOut{}, fmt.Errorf("done %q: use true, false or all", in.Done)
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, listTasksOut{}, err
	}
	ts, err := s.api.Tasks(ctx, id.org(), in.ProjectID, done)
	if err != nil {
		return nil, listTasksOut{}, err
	}
	l := s.lookup(ctx, id)
	out := listTasksOut{Count: len(ts), Tasks: make([]TaskOut, 0, len(ts))}
	for _, t := range ts {
		out.Tasks = append(out.Tasks, taskOut(t, l))
	}
	return nil, out, nil
}

type listMembersOut struct {
	Count   int         `json:"count"`
	Members []MemberOut `json:"members"`
}

func (s *server) listMembers(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, listMembersOut, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, listMembersOut{}, err
	}
	ms, err := s.api.Members(ctx, id.org())
	if err != nil {
		return nil, listMembersOut{}, err
	}
	out := listMembersOut{Count: len(ms), Members: make([]MemberOut, 0, len(ms))}
	for _, m := range ms {
		out.Members = append(out.Members, MemberOut{ID: m.ID, UserID: m.UserID, Name: m.Name, Email: m.Email, Role: m.Role,
			BillableRateCents: m.BillableRate, IsPlaceholder: m.IsPlaceholder})
	}
	return nil, out, nil
}
