package models

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// SiteBatch is one group batch on the public website (/upcoming-batches and the course page).
// Dates are "YYYY-MM-DD", times "HH:MM" in Timezone. It is a schedule record, not an LMS course.
type SiteBatch struct {
	ID string `json:"id"`
	// BatchID is the public id, e.g. "ifc-we-2027-01", used in enquiry links and lead attribution.
	BatchID    string `json:"batchId"`
	CourseSlug string `json:"courseSlug"`
	Title      string `json:"title"`
	// StartDate is the confirmed first class; nil while only PlannedMonth ("2027-01") is known.
	StartDate    *string `json:"startDate"`
	PlannedMonth *string `json:"plannedMonth"`
	// ScheduleType is weekday, weekend or tba.
	ScheduleType     string   `json:"scheduleType"`
	DaysOfWeek       []string `json:"daysOfWeek"`
	StartTime        *string  `json:"startTime"`
	EndTime          *string  `json:"endTime"`
	Timezone         string   `json:"timezone"`
	NumberOfSessions int      `json:"numberOfSessions"`
	SessionHours     float64  `json:"sessionHours"`
	// CoachingFee is in CAD; nil means the website shows "Ask Vipin".
	CoachingFee  *float64 `json:"coachingFee"`
	SessionDates []string `json:"sessionDates"`
	ShowSchedule bool     `json:"showSchedule"`
	// Status is interest (interest list), open (registration open) or closed.
	Status    string    `json:"status"`
	Published bool      `json:"published"`
	Featured  bool      `json:"featured"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const siteBatchColumns = `id, batch_id, course_slug, title,
	to_char(start_date, 'YYYY-MM-DD'), planned_month, schedule_type,
	array_to_json(days_of_week)::text,
	to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI'), timezone,
	number_of_sessions, session_hours::float8, coaching_fee::float8,
	COALESCE(array_to_json(ARRAY(SELECT to_char(d, 'YYYY-MM-DD') FROM unnest(session_dates) AS d))::text, '[]'),
	show_schedule, status, published, featured, created_at, updated_at`

func scanSiteBatch(row interface{ Scan(...any) error }) (*SiteBatch, error) {
	var b SiteBatch
	var days, dates string
	var fee sql.NullFloat64
	err := row.Scan(&b.ID, &b.BatchID, &b.CourseSlug, &b.Title,
		&b.StartDate, &b.PlannedMonth, &b.ScheduleType, &days,
		&b.StartTime, &b.EndTime, &b.Timezone,
		&b.NumberOfSessions, &b.SessionHours, &fee,
		&dates, &b.ShowSchedule, &b.Status, &b.Published, &b.Featured, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if fee.Valid {
		b.CoachingFee = &fee.Float64
	}
	b.DaysOfWeek, b.SessionDates = []string{}, []string{}
	if err := json.Unmarshal([]byte(days), &b.DaysOfWeek); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(dates), &b.SessionDates); err != nil {
		return nil, err
	}
	return &b, nil
}

type SiteBatchRepository struct {
	db *sql.DB
}

func NewSiteBatchRepository(db *sql.DB) *SiteBatchRepository {
	return &SiteBatchRepository{db: db}
}

// List returns batches by start (dated first, then planned month), then title. publishedOnly is the
// website's view.
func (r *SiteBatchRepository) List(ctx context.Context, publishedOnly bool) ([]SiteBatch, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+siteBatchColumns+` FROM site_batches
		WHERE published OR NOT $1
		ORDER BY COALESCE(to_char(start_date, 'YYYY-MM-DD'), planned_month || '-99', '9999') , title, batch_id`, publishedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteBatch{}
	for rows.Next() {
		b, err := scanSiteBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// Get returns sql.ErrNoRows when there is no batch with this id.
func (r *SiteBatchRepository) Get(ctx context.Context, id string) (*SiteBatch, error) {
	return scanSiteBatch(r.db.QueryRowContext(ctx, `SELECT `+siteBatchColumns+` FROM site_batches WHERE id = $1`, id))
}

func siteBatchArgs(b *SiteBatch) []any {
	var fee any
	if b.CoachingFee != nil {
		fee = *b.CoachingFee
	}
	return []any{b.BatchID, b.CourseSlug, b.Title, b.StartDate, b.PlannedMonth, b.ScheduleType,
		tiersParam(b.DaysOfWeek), b.StartTime, b.EndTime, b.Timezone, b.NumberOfSessions, b.SessionHours, fee,
		tiersParam(b.SessionDates), b.ShowSchedule, b.Status, b.Published, b.Featured}
}

// Create saves a new batch and returns it as stored.
func (r *SiteBatchRepository) Create(ctx context.Context, b *SiteBatch) (*SiteBatch, error) {
	return scanSiteBatch(r.db.QueryRowContext(ctx, `
		INSERT INTO site_batches (batch_id, course_slug, title, start_date, planned_month, schedule_type,
		                          days_of_week, start_time, end_time, timezone, number_of_sessions, session_hours,
		                          coaching_fee, session_dates, show_schedule, status, published, featured)
		VALUES ($1, $2, $3, $4::text::date, $5, $6, $7::text[], $8::text::time, $9::text::time, $10, $11, $12, $13::float8::numeric,
		        $14::text[]::date[], $15, $16, $17, $18)
		RETURNING `+siteBatchColumns, siteBatchArgs(b)...))
}

// Update replaces every editable field of batch id. It returns sql.ErrNoRows when there is none.
func (r *SiteBatchRepository) Update(ctx context.Context, id string, b *SiteBatch) (*SiteBatch, error) {
	return scanSiteBatch(r.db.QueryRowContext(ctx, `
		UPDATE site_batches SET batch_id = $1, course_slug = $2, title = $3, start_date = $4::text::date,
		       planned_month = $5, schedule_type = $6, days_of_week = $7::text[], start_time = $8::text::time,
		       end_time = $9::text::time, timezone = $10, number_of_sessions = $11, session_hours = $12,
		       coaching_fee = $13::float8::numeric, session_dates = $14::text[]::date[], show_schedule = $15, status = $16,
		       published = $17, featured = $18
		WHERE id = $19
		RETURNING `+siteBatchColumns, append(siteBatchArgs(b), id)...))
}

// Delete removes batch id; false when there was none.
func (r *SiteBatchRepository) Delete(ctx context.Context, id string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM site_batches WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
