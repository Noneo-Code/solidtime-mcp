package mcpserver

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"testing"
)

const (
	entriesPath = "/api/v1/organizations/org1/time-entries"
	reportPath  = "/api/v1/organizations/org1/time-entries/aggregate"
)

var readTools = []string{
	"get_active_timer", "list_clients", "list_members", "list_projects", "list_tags",
	"list_tasks", "list_time_entries", "time_report", "whoami",
}

var writeTools = []string{
	"create_client", "create_project", "create_tag", "create_task", "create_time_entry",
	"delete_time_entry", "start_timer", "stop_timer", "update_client", "update_project",
	"update_task", "update_time_entry",
}

func toolNames(t *testing.T, opts Options) []string {
	t.Helper()
	cs := connect(t, newFake(t), opts)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}
	sort.Strings(names)
	return names
}

func TestToolsListed(t *testing.T) {
	want := append(append([]string{}, readTools...), writeTools...)
	sort.Strings(want)
	if got := strings.Join(toolNames(t, Options{}), ","); got != strings.Join(want, ",") {
		t.Fatalf("tools = %s\nwant    %s", got, strings.Join(want, ","))
	}
}

func TestReadOnlyRegistersNoWriteTool(t *testing.T) {
	if got := strings.Join(toolNames(t, Options{ReadOnly: true}), ","); got != strings.Join(readTools, ",") {
		t.Fatalf("tools = %s\nwant    %s", got, strings.Join(readTools, ","))
	}
}

func TestWhoamiResolvesTheOnlyMembership(t *testing.T) {
	cs := connect(t, newFake(t), Options{})
	out := call(t, cs, "whoami", nil)
	if at(t, out, "member_id") != "m1" || at(t, out, "organization", "name") != "Noneo" ||
		at(t, out, "organization", "currency") != "EUR" || at(t, out, "user", "timezone") != "Europe/Paris" {
		t.Fatalf("whoami = %v", out)
	}
	if got := at(t, out, "now_local"); got != "2026-12-14T10:00:00+01:00" {
		t.Errorf("now_local = %v", got)
	}
}

func twoOrgs(f *fakeAPI) {
	f.memberships = append(f.memberships,
		obj{"id": "m9", "role": "employee", "organization": obj{"id": "org2", "name": "Autre", "currency": "EUR"}})
}

func TestSeveralOrganizationsNeedOneChosen(t *testing.T) {
	f := newFake(t)
	twoOrgs(f)
	msg := callErr(t, connect(t, f, Options{}), "whoami", nil)
	for _, want := range []string{"SOLIDTIME_ORGANIZATION_ID", "org1", "Noneo", "org2", "Autre"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q lacks %q", msg, want)
		}
	}
}

func TestConfiguredOrganizationIsUsed(t *testing.T) {
	f := newFake(t)
	twoOrgs(f)
	out := call(t, connect(t, f, Options{OrganizationID: "org2"}), "whoami", nil)
	if at(t, out, "member_id") != "m9" || at(t, out, "role") != "employee" {
		t.Fatalf("whoami = %v", out)
	}
	if len(at(t, out, "other_organizations").([]any)) != 1 {
		t.Errorf("other_organizations = %v", at(t, out, "other_organizations"))
	}
}

func TestUnknownConfiguredOrganizationFails(t *testing.T) {
	msg := callErr(t, connect(t, newFake(t), Options{OrganizationID: "nope"}), "whoami", nil)
	if !strings.Contains(msg, "nope") || !strings.Contains(msg, "org1") {
		t.Fatalf("error = %q", msg)
	}
}

func TestListTimeEntriesDefaultsToOwnEntriesAndSpecFilters(t *testing.T) {
	f := newFake(t)
	f.entries = []obj{{
		"id": "e1", "start": "2026-12-14T08:00:00Z", "end": "2026-12-14T09:30:00Z", "duration": 5400,
		"description": "Intégration", "project_id": "p1", "task_id": "t1", "tags": []string{"g1"}, "billable": true, "type": "work",
	}}
	f.total = 3
	cs := connect(t, f, Options{})
	out := call(t, cs, "list_time_entries", obj{"start": "2026-12-14", "end": "2026-12-14", "project_ids": []string{"p1"}, "limit": 1})

	q := f.only("GET", entriesPath).Query
	want := url.Values{
		"member_id":     {"m1"},
		"project_ids[]": {"p1"},
		"start":         {"2026-12-13T23:00:00Z"},
		"end":           {"2026-12-14T23:00:00Z"},
		"limit":         {"1"},
	}
	if q.Encode() != want.Encode() {
		t.Errorf("query = %s\nwant    %s", q.Encode(), want.Encode())
	}
	if at(t, out, "total") != 3.0 || at(t, out, "has_more") != true {
		t.Errorf("paging = %v", out)
	}
	e := at(t, out, "entries", 0)
	checks := map[string]any{
		"project_name": "Site vitrine", "client_name": "ACME", "task_name": "Maquette",
		"start_local": "2026-12-14T09:00:00+01:00", "end_local": "2026-12-14T10:30:00+01:00",
		"duration": "1h30m", "running": false,
	}
	for k, v := range checks {
		if got := at(t, e, k); got != v {
			t.Errorf("entry %s = %v, want %v", k, got, v)
		}
	}
	if at(t, e, "tags", 0, "name") != "dev" {
		t.Errorf("tags = %v", at(t, e, "tags"))
	}
}

func TestListTimeEntriesOfAllMembers(t *testing.T) {
	f := newFake(t)
	cs := connect(t, f, Options{})
	call(t, cs, "list_time_entries", obj{"all_members": true})
	if q := f.only("GET", entriesPath).Query; q.Has("member_id") || q.Has("member_ids[]") {
		t.Errorf("query = %s", q.Encode())
	}
}

func TestListTimeEntriesOfChosenMembers(t *testing.T) {
	f := newFake(t)
	cs := connect(t, f, Options{})
	call(t, cs, "list_time_entries", obj{"member_ids": []string{"m2"}})
	q := f.only("GET", entriesPath).Query
	if q.Has("member_id") || strings.Join(q["member_ids[]"], ",") != "m2" {
		t.Errorf("query = %s", q.Encode())
	}
}

func TestTimeReportNamesTheGroups(t *testing.T) {
	f := newFake(t)
	f.aggregate = obj{"seconds": 9000, "cost": 12000, "grouped_type": "project", "grouped_data": []obj{
		{"key": "p1", "seconds": 5400, "cost": 12000, "grouped_type": "user", "grouped_data": []obj{
			{"key": "u2", "seconds": 5400, "cost": 12000, "grouped_type": nil, "grouped_data": nil},
		}},
		{"key": nil, "seconds": 3600, "cost": 0, "grouped_type": nil, "grouped_data": nil},
	}}
	cs := connect(t, f, Options{})
	out := call(t, cs, "time_report", obj{"group_by": "project", "sub_group_by": "user", "start": "2026-12-01", "end": "2026-12-31", "billable": true})

	q := f.only("GET", reportPath).Query
	if q.Get("group") != "project" || q.Get("sub_group") != "user" || q.Get("member_id") != "m1" ||
		q.Get("billable") != "true" || q.Get("start") != "2026-11-30T23:00:00Z" || q.Get("end") != "2026-12-31T23:00:00Z" {
		t.Errorf("query = %s", q.Encode())
	}
	if at(t, out, "total_duration") != "2h30m" || at(t, out, "total_cost_cents") != 12000.0 || at(t, out, "currency") != "EUR" {
		t.Errorf("totals = %v", out)
	}
	if at(t, out, "groups", 0, "name") != "Site vitrine" || at(t, out, "groups", 1, "name") != "(none)" {
		t.Errorf("groups = %v", at(t, out, "groups"))
	}
	if at(t, out, "groups", 0, "groups", 0, "name") != "Morty" {
		t.Errorf("sub groups = %v", at(t, out, "groups", 0, "groups"))
	}
}

func TestTimeReportRejectsUnknownGroup(t *testing.T) {
	msg := callErr(t, connect(t, newFake(t), Options{}), "time_report", obj{"group_by": "planet"})
	if !strings.Contains(msg, "group_by") {
		t.Fatalf("error = %q", msg)
	}
}

func TestStartTimerRefusesWhileOneRuns(t *testing.T) {
	f := newFake(t)
	f.active = obj{"id": "e9", "start": "2026-12-14T07:00:00Z", "end": nil, "description": "Support", "tags": []string{}}
	msg := callErr(t, connect(t, f, Options{}), "start_timer", obj{"description": "Autre chose"})
	if !strings.Contains(msg, "already running") || !strings.Contains(msg, "stop_timer") {
		t.Errorf("error = %q", msg)
	}
	if n := len(f.requests("POST", entriesPath)); n != 0 {
		t.Errorf("%d entries created", n)
	}
}

func TestStartTimerTakesBillableFromProject(t *testing.T) {
	f := newFake(t)
	cs := connect(t, f, Options{})
	out := call(t, cs, "start_timer", obj{"description": "Intégration", "project_id": "p1", "tag_ids": []string{"g1"}})
	b := f.only("POST", entriesPath).Body
	if b["member_id"] != "m1" || b["start"] != "2026-12-14T09:00:00Z" || b["billable"] != true || b["project_id"] != "p1" {
		t.Errorf("body = %v", b)
	}
	if _, ok := b["end"]; ok {
		t.Errorf("a running entry must not send end: %v", b)
	}
	if at(t, out, "entry", "running") != true {
		t.Errorf("out = %v", out)
	}
}

func TestStopTimerEndsTheRunningEntry(t *testing.T) {
	f := newFake(t)
	f.active = obj{"id": "e9", "start": "2026-12-14T07:00:00Z", "end": nil, "tags": []string{}}
	call(t, connect(t, f, Options{}), "stop_timer", nil)
	if b := f.only("PUT", entriesPath+"/e9").Body; b["end"] != "2026-12-14T09:00:00Z" {
		t.Errorf("body = %v", b)
	}
}

// The API reports a running entry with duration 0, not null.
func TestActiveTimerShowsElapsedTime(t *testing.T) {
	f := newFake(t)
	f.active = obj{"id": "e9", "start": "2026-12-14T07:30:00Z", "end": nil, "duration": 0, "tags": []string{}}
	entry, _ := call(t, connect(t, f, Options{}), "get_active_timer", nil)["entry"].(map[string]any)
	if entry["duration_seconds"] != float64(5400) || entry["duration"] != "1h30m" {
		t.Errorf("entry = %v", entry)
	}
}

func TestStopTimerWithoutTimerFails(t *testing.T) {
	msg := callErr(t, connect(t, newFake(t), Options{}), "stop_timer", nil)
	if !strings.Contains(msg, "no timer") {
		t.Errorf("error = %q", msg)
	}
}

func TestCreateTimeEntryReadsLocalTimes(t *testing.T) {
	f := newFake(t)
	cs := connect(t, f, Options{})
	call(t, cs, "create_time_entry", obj{"start": "2026-12-14T09:00", "end": "2026-12-14T10:30", "project_id": "p2", "description": "Compta"})
	b := f.only("POST", entriesPath).Body
	if b["start"] != "2026-12-14T08:00:00Z" || b["end"] != "2026-12-14T09:30:00Z" || b["billable"] != false || b["member_id"] != "m1" {
		t.Errorf("body = %v", b)
	}
}

func TestCreateTimeEntryRejectsEndBeforeStart(t *testing.T) {
	msg := callErr(t, connect(t, newFake(t), Options{}), "create_time_entry", obj{"start": "2026-12-14T10:00", "end": "2026-12-14T09:00"})
	if !strings.Contains(msg, "end") {
		t.Errorf("error = %q", msg)
	}
}

func TestUpdateTimeEntrySendsOnlyGivenFields(t *testing.T) {
	f := newFake(t)
	f.entries = []obj{{"id": "e1", "start": "2026-12-14T08:00:00Z", "end": "2026-12-14T09:00:00Z", "project_id": "p1", "tags": []string{}}}
	call(t, connect(t, f, Options{}), "update_time_entry", obj{"id": "e1", "project_id": "", "tag_ids": []string{}})
	b := f.only("PUT", entriesPath+"/e1").Body
	if v, ok := b["project_id"]; !ok || v != nil {
		t.Errorf("project_id should be cleared: %v", b)
	}
	if tags, ok := b["tags"].([]any); !ok || len(tags) != 0 {
		t.Errorf("tags should be emptied: %v", b)
	}
	if len(b) != 2 {
		t.Errorf("unexpected fields: %v", b)
	}
}

func TestUpdateTimeEntryNeedsAField(t *testing.T) {
	callErr(t, connect(t, newFake(t), Options{}), "update_time_entry", obj{"id": "e1"})
}

func TestDeleteTimeEntry(t *testing.T) {
	f := newFake(t)
	f.entries = []obj{{"id": "e1", "start": "2026-12-14T08:00:00Z", "tags": []string{}}}
	out := call(t, connect(t, f, Options{}), "delete_time_entry", obj{"id": "e1"})
	f.only("DELETE", entriesPath+"/e1")
	if at(t, out, "deleted") != true {
		t.Errorf("out = %v", out)
	}
}

func TestUpdateProjectKeepsTheOtherFields(t *testing.T) {
	f := newFake(t)
	call(t, connect(t, f, Options{}), "update_project", obj{"id": "p1", "is_archived": true})
	b := f.only("PUT", "/api/v1/organizations/org1/projects/p1").Body
	want := obj{"name": "Site vitrine", "color": "#ef5350", "is_billable": true, "client_id": "c1", "is_archived": true,
		"estimated_time": 36000.0, "is_public": false}
	for k, v := range want {
		if b[k] != v {
			t.Errorf("%s = %v, want %v (body %v)", k, b[k], v, b)
		}
	}
	if _, ok := b["billable_rate"]; ok {
		t.Errorf("billable_rate sent although unchanged: %v", b)
	}
}

func TestCreateProjectDefaults(t *testing.T) {
	f := newFake(t)
	call(t, connect(t, f, Options{}), "create_project", obj{"name": "Refonte", "client_id": "c1", "estimated_hours": 12.5})
	b := f.only("POST", "/api/v1/organizations/org1/projects").Body
	if b["is_billable"] != false || b["client_id"] != "c1" || b["estimated_time"] != 45000.0 {
		t.Errorf("body = %v", b)
	}
	if c, _ := b["color"].(string); len(c) != 7 || c[0] != '#' || strings.ToLower(c) != c {
		t.Errorf("color = %v", b["color"])
	}
}

func TestUpdateClientReadsTheCurrentName(t *testing.T) {
	f := newFake(t)
	call(t, connect(t, f, Options{}), "update_client", obj{"id": "c1", "is_archived": true})
	b := f.only("PUT", "/api/v1/organizations/org1/clients/c1").Body
	if b["name"] != "ACME" || b["is_archived"] != true {
		t.Errorf("body = %v", b)
	}
}

func TestUpdateTaskReadsTheCurrentName(t *testing.T) {
	f := newFake(t)
	call(t, connect(t, f, Options{}), "update_task", obj{"id": "t1", "is_done": true})
	b := f.only("PUT", "/api/v1/organizations/org1/tasks/t1").Body
	if b["name"] != "Maquette" || b["is_done"] != true {
		t.Errorf("body = %v", b)
	}
}

func TestListProjectsNamesClients(t *testing.T) {
	f := newFake(t)
	out := call(t, connect(t, f, Options{}), "list_projects", nil)
	if at(t, out, "count") != 2.0 || at(t, out, "projects", 0, "client_name") != "ACME" || at(t, out, "projects", 0, "spent_duration") != "1h30m" {
		t.Errorf("out = %v", out)
	}
	if q := f.only("GET", "/api/v1/organizations/org1/projects").Query; q.Get("archived") != "false" {
		t.Errorf("query = %s", q.Encode())
	}
}

func TestAPIErrorsBecomeToolErrors(t *testing.T) {
	f := newFake(t)
	f.fail["POST /api/v1/organizations/org1/tags"] = 422
	msg := callErr(t, connect(t, f, Options{}), "create_tag", obj{"name": "dev"})
	if !strings.Contains(msg, "name: The name has already been taken.") {
		t.Errorf("error = %q", msg)
	}
}
