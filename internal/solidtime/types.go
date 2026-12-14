package solidtime

// User is the authenticated user (GET /v1/users/me).
type User struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Timezone  string `json:"timezone"`
	WeekStart string `json:"week_start"`
}

// Membership is one of the user's organization memberships. Its ID is the
// member ID the organization endpoints expect, not the user ID.
type Membership struct {
	ID           string       `json:"id"`
	Role         string       `json:"role"`
	Organization Organization `json:"organization"`
}

// Organization is the organization of a membership.
type Organization struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
}

// Member is a member of an organization.
type Member struct {
	ID            string `json:"id"`
	UserID        string `json:"user_id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Role          string `json:"role"`
	IsPlaceholder bool   `json:"is_placeholder"`
	BillableRate  *int64 `json:"billable_rate"`
}

// TimeEntry is a time entry; Start and End are UTC timestamps
// (2006-01-02T15:04:05Z), End is nil while the timer runs.
type TimeEntry struct {
	ID          string   `json:"id"`
	Start       string   `json:"start"`
	End         *string  `json:"end"`
	Duration    *int64   `json:"duration"`
	Description *string  `json:"description"`
	TaskID      *string  `json:"task_id"`
	ProjectID   *string  `json:"project_id"`
	UserID      string   `json:"user_id"`
	Tags        []string `json:"tags"`
	Billable    bool     `json:"billable"`
	Type        string   `json:"type"`
}

// Aggregate is one node of an aggregated report: the totals of the filtered
// entries, broken down in GroupedData when a group was requested. Key is the
// group value (an ID, a date or a flag), nil for "none".
type Aggregate struct {
	Key         *string     `json:"key"`
	Seconds     int64       `json:"seconds"`
	Cost        *int64      `json:"cost"`
	GroupedType *string     `json:"grouped_type"`
	GroupedData []Aggregate `json:"grouped_data"`
}

// Project is a project. Amounts are cents, times are seconds.
type Project struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Color         string  `json:"color"`
	ClientID      *string `json:"client_id"`
	IsArchived    bool    `json:"is_archived"`
	BillableRate  *int64  `json:"billable_rate"`
	IsBillable    bool    `json:"is_billable"`
	EstimatedTime *int64  `json:"estimated_time"`
	SpentTime     int64   `json:"spent_time"`
	IsPublic      bool    `json:"is_public"`
}

// Client is a client of the organization.
type Client struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsArchived bool   `json:"is_archived"`
}

// Tag is a time entry tag.
type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Task is a task of a project. Times are seconds.
type Task struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	IsDone        bool   `json:"is_done"`
	ProjectID     string `json:"project_id"`
	EstimatedTime *int64 `json:"estimated_time"`
	SpentTime     int64  `json:"spent_time"`
}
