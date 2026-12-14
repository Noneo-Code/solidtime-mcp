package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Noneo-Code/solidtime-mcp/internal/solidtime"
)

// projectColors is the palette new projects pick from when no color is given.
var projectColors = [...]string{"#ef5350", "#ec407a", "#ab47bc", "#7e57c2", "#5c6bc0", "#42a5f5", "#29b6f6", "#26c6da",
	"#26a69a", "#66bb6a", "#9ccc65", "#d4e157", "#ffee58", "#ffca28", "#ffa726", "#ff7043", "#8d6e63", "#78909c"}

var reColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func (s *server) addWriteTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "start_timer", Annotations: annCreate,
		Description: "Start a timer for the user, now or at a given start. Refuses while another timer runs (stop_timer first). " +
			"billable defaults to the project's setting, like the web app."}, s.startTimer)
	mcp.AddTool(srv, &mcp.Tool{Name: "stop_timer", Annotations: annUpdate,
		Description: "Stop the user's running timer, now or at a given end."}, s.stopTimer)
	mcp.AddTool(srv, &mcp.Tool{Name: "create_time_entry", Annotations: annCreate,
		Description: "Log a finished block of work for the user, with start and end. One entry per block. " +
			"billable defaults to the project's setting, like the web app."}, s.createTimeEntry)
	mcp.AddTool(srv, &mcp.Tool{Name: "update_time_entry", Annotations: annUpdate,
		Description: "Change fields of a time entry; only the fields given change. An empty project_id, task_id or description clears it, " +
			"tag_ids replaces every tag ([] removes them)."}, s.updateTimeEntry)
	mcp.AddTool(srv, &mcp.Tool{Name: "delete_time_entry", Annotations: annDestructive,
		Description: "Delete a time entry for good. Confirm with the user first."}, s.deleteTimeEntry)
	mcp.AddTool(srv, &mcp.Tool{Name: "create_project", Annotations: annCreate,
		Description: "Create a project, for a client or internal. The name must be unique per client."}, s.createProject)
	mcp.AddTool(srv, &mcp.Tool{Name: "update_project", Annotations: annUpdate,
		Description: "Change fields of a project (name, client, color, billable settings, estimate) or archive it; only the fields given change."}, s.updateProject)
	mcp.AddTool(srv, &mcp.Tool{Name: "create_client", Annotations: annCreate,
		Description: "Create a client."}, s.createClient)
	mcp.AddTool(srv, &mcp.Tool{Name: "update_client", Annotations: annUpdate,
		Description: "Rename a client or archive it; only the fields given change."}, s.updateClient)
	mcp.AddTool(srv, &mcp.Tool{Name: "create_tag", Annotations: annCreate,
		Description: "Create a time entry tag."}, s.createTag)
	mcp.AddTool(srv, &mcp.Tool{Name: "create_task", Annotations: annCreate,
		Description: "Create a task in a project."}, s.createTask)
	mcp.AddTool(srv, &mcp.Tool{Name: "update_task", Annotations: annUpdate,
		Description: "Rename a task, mark it done or open, or change its estimate; only the fields given change."}, s.updateTask)
}

type entryResult struct {
	Entry EntryOut `json:"entry"`
}

// billableFor is the billable flag of a new entry: the one given, else the
// project's default, else false.
func (s *server) billableFor(ctx context.Context, org, projectID string, given *bool) (bool, error) {
	if given != nil {
		return *given, nil
	}
	if projectID == "" {
		return false, nil
	}
	p, err := s.api.Project(ctx, org, projectID)
	if err != nil {
		return false, fmt.Errorf("project %s: %w", projectID, err)
	}
	return p.IsBillable, nil
}

// EntryFieldsIn are the optional fields of a new time entry.
type EntryFieldsIn struct {
	Description string   `json:"description,omitempty" jsonschema:"what was done"`
	ProjectID   string   `json:"project_id,omitempty" jsonschema:"project ID from list_projects"`
	TaskID      string   `json:"task_id,omitempty" jsonschema:"task ID from list_tasks (a task of the project)"`
	TagIDs      []string `json:"tag_ids,omitempty" jsonschema:"tag IDs from list_tags"`
	Billable    *bool    `json:"billable,omitempty" jsonschema:"default: the project's is_billable, false without project"`
}

func (s *server) newEntryBody(ctx context.Context, id *identity, in EntryFieldsIn, start time.Time) (map[string]any, error) {
	billable, err := s.billableFor(ctx, id.org(), in.ProjectID, in.Billable)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"member_id": id.member.ID, "start": utc(start), "billable": billable}
	if in.Description != "" {
		body["description"] = in.Description
	}
	if in.ProjectID != "" {
		body["project_id"] = in.ProjectID
	}
	if in.TaskID != "" {
		body["task_id"] = in.TaskID
	}
	if len(in.TagIDs) > 0 {
		body["tags"] = in.TagIDs
	}
	return body, nil
}

type startTimerIn struct {
	EntryFieldsIn
	Start string `json:"start,omitempty" jsonschema:"start time if not now: YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
}

func (s *server) startTimer(ctx context.Context, _ *mcp.CallToolRequest, in startTimerIn) (*mcp.CallToolResult, entryResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, entryResult{}, err
	}
	start := s.now()
	if in.Start != "" {
		if start, err = parseTime(in.Start, id.loc); err != nil {
			return nil, entryResult{}, fmt.Errorf("start: %w", err)
		}
	}
	running, err := s.api.ActiveTimeEntry(ctx)
	if err != nil {
		return nil, entryResult{}, err
	}
	if running != nil {
		r := s.entryOut(*running, id, s.lookup(ctx, id))
		return nil, entryResult{}, fmt.Errorf("a timer is already running since %s (%q, entry %s): call stop_timer first", r.StartLocal, r.Description, r.ID)
	}
	body, err := s.newEntryBody(ctx, id, in.EntryFieldsIn, start)
	if err != nil {
		return nil, entryResult{}, err
	}
	e, err := s.api.CreateTimeEntry(ctx, id.org(), body)
	if err != nil {
		return nil, entryResult{}, err
	}
	return nil, entryResult{Entry: s.entryOut(e, id, s.lookup(ctx, id))}, nil
}

type stopTimerIn struct {
	End string `json:"end,omitempty" jsonschema:"stop time if not now: YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
}

func (s *server) stopTimer(ctx context.Context, _ *mcp.CallToolRequest, in stopTimerIn) (*mcp.CallToolResult, entryResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, entryResult{}, err
	}
	end := s.now()
	if in.End != "" {
		if end, err = parseTime(in.End, id.loc); err != nil {
			return nil, entryResult{}, fmt.Errorf("end: %w", err)
		}
	}
	running, err := s.api.ActiveTimeEntry(ctx)
	if err != nil {
		return nil, entryResult{}, err
	}
	if running == nil {
		return nil, entryResult{}, errors.New("no timer is running")
	}
	e, err := s.api.UpdateTimeEntry(ctx, id.org(), running.ID, map[string]any{"end": utc(end)})
	if err != nil {
		return nil, entryResult{}, err
	}
	return nil, entryResult{Entry: s.entryOut(e, id, s.lookup(ctx, id))}, nil
}

type createEntryIn struct {
	Start string `json:"start" jsonschema:"YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
	End   string `json:"end" jsonschema:"YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
	EntryFieldsIn
}

func (s *server) createTimeEntry(ctx context.Context, _ *mcp.CallToolRequest, in createEntryIn) (*mcp.CallToolResult, entryResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, entryResult{}, err
	}
	start, err := parseTime(in.Start, id.loc)
	if err != nil {
		return nil, entryResult{}, fmt.Errorf("start: %w", err)
	}
	end, err := parseTime(in.End, id.loc)
	if err != nil {
		return nil, entryResult{}, fmt.Errorf("end: %w", err)
	}
	if !end.After(start) {
		return nil, entryResult{}, fmt.Errorf("end (%s) must be after start (%s)", utc(end), utc(start))
	}
	body, err := s.newEntryBody(ctx, id, in.EntryFieldsIn, start)
	if err != nil {
		return nil, entryResult{}, err
	}
	body["end"] = utc(end)
	e, err := s.api.CreateTimeEntry(ctx, id.org(), body)
	if err != nil {
		return nil, entryResult{}, err
	}
	return nil, entryResult{Entry: s.entryOut(e, id, s.lookup(ctx, id))}, nil
}

type updateEntryIn struct {
	ID          string   `json:"id" jsonschema:"time entry ID"`
	Start       *string  `json:"start,omitempty" jsonschema:"YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
	End         *string  `json:"end,omitempty" jsonschema:"YYYY-MM-DDTHH:MM (user's timezone) or RFC 3339"`
	Description *string  `json:"description,omitempty" jsonschema:"empty clears it"`
	ProjectID   *string  `json:"project_id,omitempty" jsonschema:"empty removes the project"`
	TaskID      *string  `json:"task_id,omitempty" jsonschema:"empty removes the task"`
	TagIDs      []string `json:"tag_ids,omitempty" jsonschema:"replaces every tag; [] removes them"`
	Billable    *bool    `json:"billable,omitempty"`
}

func (s *server) updateTimeEntry(ctx context.Context, _ *mcp.CallToolRequest, in updateEntryIn) (*mcp.CallToolResult, entryResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, entryResult{}, err
	}
	fields := map[string]any{}
	for name, v := range map[string]*string{"start": in.Start, "end": in.End} {
		if v == nil {
			continue
		}
		t, err := parseTime(*v, id.loc)
		if err != nil {
			return nil, entryResult{}, fmt.Errorf("%s: %w", name, err)
		}
		fields[name] = utc(t)
	}
	for name, v := range map[string]*string{"description": in.Description, "project_id": in.ProjectID, "task_id": in.TaskID} {
		switch {
		case v == nil:
		case *v == "":
			fields[name] = nil
		default:
			fields[name] = *v
		}
	}
	if in.TagIDs != nil {
		fields["tags"] = in.TagIDs
	}
	if in.Billable != nil {
		fields["billable"] = *in.Billable
	}
	if len(fields) == 0 {
		return nil, entryResult{}, errors.New("nothing to update: give at least one field")
	}
	e, err := s.api.UpdateTimeEntry(ctx, id.org(), in.ID, fields)
	if err != nil {
		return nil, entryResult{}, err
	}
	return nil, entryResult{Entry: s.entryOut(e, id, s.lookup(ctx, id))}, nil
}

type idIn struct {
	ID string `json:"id"`
}

type deletedOut struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

func (s *server) deleteTimeEntry(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, deletedOut, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, deletedOut{}, err
	}
	if err := s.api.DeleteTimeEntry(ctx, id.org(), in.ID); err != nil {
		return nil, deletedOut{}, err
	}
	return nil, deletedOut{Deleted: true, ID: in.ID}, nil
}

type projectResult struct {
	Project ProjectOut `json:"project"`
}

type createProjectIn struct {
	Name              string   `json:"name"`
	ClientID          string   `json:"client_id,omitempty" jsonschema:"client ID from list_clients; empty for an internal project"`
	Color             string   `json:"color,omitempty" jsonschema:"lowercase hex color like #42a5f5; default: picked from a palette"`
	IsBillable        bool     `json:"is_billable,omitempty" jsonschema:"whether its time entries are billable by default"`
	BillableRateCents *int64   `json:"billable_rate_cents,omitempty" jsonschema:"hourly rate in cents (8000 = 80.00); default: the member or organization rate"`
	EstimatedHours    *float64 `json:"estimated_hours,omitempty" jsonschema:"time budget in hours"`
}

func pickColor(name string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	return projectColors[h.Sum32()%uint32(len(projectColors))]
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *server) createProject(ctx context.Context, _ *mcp.CallToolRequest, in createProjectIn) (*mcp.CallToolResult, projectResult, error) {
	color := in.Color
	if color == "" {
		color = pickColor(in.Name)
	}
	if !reColor.MatchString(color) {
		return nil, projectResult{}, fmt.Errorf("color %q: use a lowercase hex color like #42a5f5", color)
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, projectResult{}, err
	}
	body := map[string]any{"name": in.Name, "color": color, "is_billable": in.IsBillable, "client_id": nullable(in.ClientID)}
	if in.BillableRateCents != nil {
		body["billable_rate"] = *in.BillableRateCents
	}
	if in.EstimatedHours != nil {
		body["estimated_time"] = hoursToSeconds(*in.EstimatedHours)
	}
	p, err := s.api.CreateProject(ctx, id.org(), body)
	if err != nil {
		return nil, projectResult{}, err
	}
	return nil, projectResult{Project: projectOut(p, s.lookup(ctx, id))}, nil
}

type updateProjectIn struct {
	ID                string   `json:"id"`
	Name              *string  `json:"name,omitempty"`
	ClientID          *string  `json:"client_id,omitempty" jsonschema:"empty makes it internal (no client)"`
	Color             *string  `json:"color,omitempty" jsonschema:"lowercase hex color like #42a5f5"`
	IsBillable        *bool    `json:"is_billable,omitempty"`
	BillableRateCents *int64   `json:"billable_rate_cents,omitempty" jsonschema:"hourly rate in cents"`
	EstimatedHours    *float64 `json:"estimated_hours,omitempty" jsonschema:"time budget in hours; 0 removes it"`
	IsArchived        *bool    `json:"is_archived,omitempty"`
}

// updateProject sends the whole project: the API requires name, color,
// is_billable and client_id on every update.
func (s *server) updateProject(ctx context.Context, _ *mcp.CallToolRequest, in updateProjectIn) (*mcp.CallToolResult, projectResult, error) {
	if in.Color != nil && !reColor.MatchString(*in.Color) {
		return nil, projectResult{}, fmt.Errorf("color %q: use a lowercase hex color like #42a5f5", *in.Color)
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, projectResult{}, err
	}
	cur, err := s.api.Project(ctx, id.org(), in.ID)
	if err != nil {
		return nil, projectResult{}, err
	}
	body := map[string]any{
		"name": cur.Name, "color": cur.Color, "is_billable": cur.IsBillable, "client_id": cur.ClientID,
		"is_archived": cur.IsArchived, "is_public": cur.IsPublic, "estimated_time": cur.EstimatedTime,
	}
	if in.Name != nil {
		body["name"] = *in.Name
	}
	if in.ClientID != nil {
		body["client_id"] = nullable(*in.ClientID)
	}
	if in.Color != nil {
		body["color"] = *in.Color
	}
	if in.IsBillable != nil {
		body["is_billable"] = *in.IsBillable
	}
	if in.BillableRateCents != nil {
		body["billable_rate"] = *in.BillableRateCents
	}
	if in.EstimatedHours != nil {
		body["estimated_time"] = hoursToSeconds(*in.EstimatedHours)
	}
	if in.IsArchived != nil {
		body["is_archived"] = *in.IsArchived
	}
	p, err := s.api.UpdateProject(ctx, id.org(), in.ID, body)
	if err != nil {
		return nil, projectResult{}, err
	}
	return nil, projectResult{Project: projectOut(p, s.lookup(ctx, id))}, nil
}

type clientResult struct {
	Client ClientOut `json:"client"`
}

type nameIn struct {
	Name string `json:"name"`
}

func (s *server) createClient(ctx context.Context, _ *mcp.CallToolRequest, in nameIn) (*mcp.CallToolResult, clientResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, clientResult{}, err
	}
	c, err := s.api.CreateClient(ctx, id.org(), map[string]any{"name": in.Name})
	if err != nil {
		return nil, clientResult{}, err
	}
	return nil, clientResult{Client: clientOut(c)}, nil
}

type updateClientIn struct {
	ID         string  `json:"id"`
	Name       *string `json:"name,omitempty"`
	IsArchived *bool   `json:"is_archived,omitempty"`
}

func (s *server) updateClient(ctx context.Context, _ *mcp.CallToolRequest, in updateClientIn) (*mcp.CallToolResult, clientResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, clientResult{}, err
	}
	body := map[string]any{}
	if in.Name != nil {
		body["name"] = *in.Name
	} else {
		// The API requires the name on every update and has no single-client read.
		cs, err := s.api.Clients(ctx, id.org(), "all")
		if err != nil {
			return nil, clientResult{}, err
		}
		for _, c := range cs {
			if c.ID == in.ID {
				body["name"] = c.Name
			}
		}
		if body["name"] == nil {
			return nil, clientResult{}, fmt.Errorf("client %s not found: use list_clients with archived=all", in.ID)
		}
	}
	if in.IsArchived != nil {
		body["is_archived"] = *in.IsArchived
	}
	c, err := s.api.UpdateClient(ctx, id.org(), in.ID, body)
	if err != nil {
		return nil, clientResult{}, err
	}
	return nil, clientResult{Client: clientOut(c)}, nil
}

type tagResult struct {
	Tag NamedRef `json:"tag"`
}

func (s *server) createTag(ctx context.Context, _ *mcp.CallToolRequest, in nameIn) (*mcp.CallToolResult, tagResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, tagResult{}, err
	}
	t, err := s.api.CreateTag(ctx, id.org(), map[string]any{"name": in.Name})
	if err != nil {
		return nil, tagResult{}, err
	}
	return nil, tagResult{Tag: NamedRef{ID: t.ID, Name: t.Name}}, nil
}

type taskResult struct {
	Task TaskOut `json:"task"`
}

type createTaskIn struct {
	ProjectID      string   `json:"project_id" jsonschema:"project ID from list_projects"`
	Name           string   `json:"name"`
	EstimatedHours *float64 `json:"estimated_hours,omitempty" jsonschema:"time budget in hours"`
}

func (s *server) createTask(ctx context.Context, _ *mcp.CallToolRequest, in createTaskIn) (*mcp.CallToolResult, taskResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, taskResult{}, err
	}
	body := map[string]any{"project_id": in.ProjectID, "name": in.Name}
	if in.EstimatedHours != nil {
		body["estimated_time"] = hoursToSeconds(*in.EstimatedHours)
	}
	t, err := s.api.CreateTask(ctx, id.org(), body)
	if err != nil {
		return nil, taskResult{}, err
	}
	return nil, taskResult{Task: taskOut(t, s.lookup(ctx, id))}, nil
}

type updateTaskIn struct {
	ID             string   `json:"id"`
	Name           *string  `json:"name,omitempty"`
	IsDone         *bool    `json:"is_done,omitempty"`
	EstimatedHours *float64 `json:"estimated_hours,omitempty" jsonschema:"time budget in hours; 0 removes it"`
}

// updateTask sends the name and estimate with every update, as the API
// requires the name and would otherwise clear the estimate.
func (s *server) updateTask(ctx context.Context, _ *mcp.CallToolRequest, in updateTaskIn) (*mcp.CallToolResult, taskResult, error) {
	id, err := s.identity(ctx)
	if err != nil {
		return nil, taskResult{}, err
	}
	ts, err := s.api.Tasks(ctx, id.org(), "", "all")
	if err != nil {
		return nil, taskResult{}, err
	}
	var cur *solidtime.Task
	for i := range ts {
		if ts[i].ID == in.ID {
			cur = &ts[i]
		}
	}
	if cur == nil {
		return nil, taskResult{}, fmt.Errorf("task %s not found: use list_tasks with done=all", in.ID)
	}
	body := map[string]any{"name": cur.Name, "is_done": cur.IsDone, "estimated_time": cur.EstimatedTime}
	if in.Name != nil {
		body["name"] = *in.Name
	}
	if in.IsDone != nil {
		body["is_done"] = *in.IsDone
	}
	if in.EstimatedHours != nil {
		body["estimated_time"] = hoursToSeconds(*in.EstimatedHours)
	}
	t, err := s.api.UpdateTask(ctx, id.org(), in.ID, body)
	if err != nil {
		return nil, taskResult{}, err
	}
	return nil, taskResult{Task: taskOut(t, s.lookup(ctx, id))}, nil
}
