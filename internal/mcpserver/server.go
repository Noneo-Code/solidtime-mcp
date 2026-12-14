// Package mcpserver exposes solidtime as Model Context Protocol tools.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Noneo-Code/solidtime-mcp/internal/solidtime"
)

const instructions = "Read and log time in solidtime, the time tracker. " +
	"Times: solidtime stores UTC. Tools accept YYYY-MM-DD for whole days and YYYY-MM-DDTHH:MM in the user's own timezone " +
	"(whoami gives it, with the current local time), or RFC 3339 with an offset; they return UTC and local times. " +
	"Reads cover the user's own time entries unless all_members or member_ids is given (only owners, admins and managers see other members). " +
	"Use time_report for totals (per day, project, client...) instead of adding up entries. " +
	"Look up IDs with list_projects, list_clients, list_tasks and list_tags before writing; never invent an ID. " +
	"Amounts are cents in the organization's currency, durations are seconds. " +
	"Only one timer runs at a time: stop_timer before start_timer. Ask the user before deleting anything."

// Options configures the server.
type Options struct {
	// OrganizationID picks the organization when the user belongs to several.
	OrganizationID string
	// ReadOnly leaves out every tool that writes.
	ReadOnly bool
	Version  string
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

type server struct {
	api  *solidtime.API
	opts Options

	mu sync.Mutex
	id *identity // resolved on the first tool call
}

// identity is who the token belongs to, in which organization.
type identity struct {
	user   solidtime.User
	member solidtime.Membership
	others []solidtime.Membership
	loc    *time.Location
}

func (id *identity) org() string { return id.member.Organization.ID }

// New builds the MCP server over api.
func New(api *solidtime.API, opts Options) *mcp.Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &server{api: api, opts: opts}
	srv := mcp.NewServer(&mcp.Implementation{Name: "solidtime-mcp", Title: "solidtime", Version: opts.Version},
		&mcp.ServerOptions{Instructions: instructions})
	s.addReadTools(srv)
	if !opts.ReadOnly {
		s.addWriteTools(srv)
	}
	return srv
}

func (s *server) now() time.Time { return s.opts.Now() }

// identity resolves the user and their membership once; a failure is retried
// on the next call.
func (s *server) identity(ctx context.Context) (*identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id != nil {
		return s.id, nil
	}
	user, err := s.api.Me(ctx)
	if err != nil {
		return nil, err
	}
	ms, err := s.api.Memberships(ctx)
	if err != nil {
		return nil, err
	}
	member, others, err := chooseMembership(ms, s.opts.OrganizationID)
	if err != nil {
		return nil, err
	}
	loc := time.UTC
	if user.Timezone != "" {
		if l, err := time.LoadLocation(user.Timezone); err == nil {
			loc = l
		}
	}
	s.id = &identity{user: user, member: member, others: others, loc: loc}
	return s.id, nil
}

func chooseMembership(ms []solidtime.Membership, orgID string) (solidtime.Membership, []solidtime.Membership, error) {
	split := func(i int) (solidtime.Membership, []solidtime.Membership, error) {
		others := make([]solidtime.Membership, 0, len(ms)-1)
		others = append(others, ms[:i]...)
		return ms[i], append(others, ms[i+1:]...), nil
	}
	if orgID != "" {
		for i, m := range ms {
			if m.Organization.ID == orgID {
				return split(i)
			}
		}
		return solidtime.Membership{}, nil, fmt.Errorf("SOLIDTIME_ORGANIZATION_ID %q is not one of this account's organizations: %s", orgID, listOrgs(ms))
	}
	switch len(ms) {
	case 0:
		return solidtime.Membership{}, nil, errors.New("this solidtime account belongs to no organization")
	case 1:
		return split(0)
	}
	return solidtime.Membership{}, nil, fmt.Errorf("this solidtime account belongs to several organizations: set SOLIDTIME_ORGANIZATION_ID to one of %s", listOrgs(ms))
}

func listOrgs(ms []solidtime.Membership) string {
	if len(ms) == 0 {
		return "(none)"
	}
	parts := make([]string, len(ms))
	for i, m := range ms {
		parts[i] = fmt.Sprintf("%s (%s)", m.Organization.ID, m.Organization.Name)
	}
	return strings.Join(parts, ", ")
}

var (
	annRead        = &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: ptr(true)}
	annCreate      = &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(true)}
	annUpdate      = &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(true)}
	annDestructive = &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(true)}
)

func ptr[T any](v T) *T { return &v }
