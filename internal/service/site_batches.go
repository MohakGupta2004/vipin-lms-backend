package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
)

var (
	ErrSiteBatchNotFound = errors.New("batch not found")
	ErrSiteBatchIDTaken  = errors.New("another batch already uses this batch id")
)

// The website's course slugs that can have group batches (lib/data/batches.ts batchCourses).
var siteBatchCourses = []string{"ifc", "csc-1", "csc-2", "cire", "rse", "llqp"}

// Canadian time zones the website can label (PT, MT, CT, EST, AT).
var siteBatchZones = []string{"America/Vancouver", "America/Edmonton", "America/Winnipeg", "America/Toronto", "America/Halifax"}

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

var (
	batchIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	monthPattern   = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
	clockPattern   = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

const maxSiteBatchSessions = 200

type SiteBatchService struct {
	repo    *models.SiteBatchRepository
	website WebsiteRevalidator
}

// NewSiteBatchService: website is told after every change; nil means it is not told (hourly refresh only).
func NewSiteBatchService(repo *models.SiteBatchRepository, website WebsiteRevalidator) *SiteBatchService {
	if website == nil {
		website = NoopRevalidator{}
	}
	return &SiteBatchService{repo: repo, website: website}
}

// ListPublished is the website's view: published batches only, for anyone.
func (s *SiteBatchService) ListPublished(ctx context.Context) ([]models.SiteBatch, error) {
	return s.repo.List(ctx, true)
}

func (s *SiteBatchService) List(ctx context.Context, user *models.User) ([]models.SiteBatch, error) {
	if user.Role != models.RoleAdmin {
		return nil, ErrForbidden
	}
	return s.repo.List(ctx, false)
}

func (s *SiteBatchService) Create(ctx context.Context, user *models.User, b models.SiteBatch) (*models.SiteBatch, error) {
	if user.Role != models.RoleAdmin {
		return nil, ErrForbidden
	}
	if err := normalizeSiteBatch(&b); err != nil {
		return nil, err
	}
	out, err := s.repo.Create(ctx, &b)
	if isUniqueViolation(err) {
		return nil, ErrSiteBatchIDTaken
	}
	if err == nil {
		s.website.Revalidate(WebsiteTagBatches)
	}
	return out, err
}

func (s *SiteBatchService) Update(ctx context.Context, user *models.User, id string, b models.SiteBatch) (*models.SiteBatch, error) {
	if user.Role != models.RoleAdmin {
		return nil, ErrForbidden
	}
	if !uuidPattern.MatchString(id) {
		return nil, ErrSiteBatchNotFound
	}
	if err := normalizeSiteBatch(&b); err != nil {
		return nil, err
	}
	out, err := s.repo.Update(ctx, id, &b)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrSiteBatchNotFound
	case isUniqueViolation(err):
		return nil, ErrSiteBatchIDTaken
	case err == nil:
		s.website.Revalidate(WebsiteTagBatches)
	}
	return out, err
}

func (s *SiteBatchService) Delete(ctx context.Context, user *models.User, id string) error {
	if user.Role != models.RoleAdmin {
		return ErrForbidden
	}
	if !uuidPattern.MatchString(id) {
		return ErrSiteBatchNotFound
	}
	found, err := s.repo.Delete(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return ErrSiteBatchNotFound
	}
	s.website.Revalidate(WebsiteTagBatches)
	return nil
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidInput}, args...)...)
}

// emptyToNil trims p and turns "" into nil.
func emptyToNil(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func isDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// normalizeSiteBatch trims and checks a batch, so what is saved is what the website can show honestly:
// registration opens only with a confirmed start date, and a class schedule needs dates to list.
func normalizeSiteBatch(b *models.SiteBatch) error {
	b.BatchID = strings.ToLower(strings.TrimSpace(b.BatchID))
	b.CourseSlug = strings.TrimSpace(b.CourseSlug)
	b.Title = strings.TrimSpace(b.Title)
	b.Timezone = strings.TrimSpace(b.Timezone)
	b.StartDate, b.PlannedMonth = emptyToNil(b.StartDate), emptyToNil(b.PlannedMonth)
	b.StartTime, b.EndTime = emptyToNil(b.StartTime), emptyToNil(b.EndTime)
	if b.Timezone == "" {
		b.Timezone = siteBatchZones[0]
	}
	if b.ScheduleType == "" {
		b.ScheduleType = "tba"
	}

	switch {
	case !batchIDPattern.MatchString(b.BatchID) || len(b.BatchID) > 64:
		return invalid("batch id must be lowercase letters, numbers and dashes, like ifc-we-2027-01")
	case !slices.Contains(siteBatchCourses, b.CourseSlug):
		return invalid("course must be one of %s", strings.Join(siteBatchCourses, ", "))
	case b.Title == "" || len(b.Title) > 120:
		return invalid("title is required (at most 120 characters)")
	case b.StartDate != nil && !isDate(*b.StartDate):
		return invalid("start date must be a date (YYYY-MM-DD)")
	case b.PlannedMonth != nil && !monthPattern.MatchString(*b.PlannedMonth):
		return invalid("planned month must look like 2027-01")
	case !slices.Contains([]string{"weekday", "weekend", "tba"}, b.ScheduleType):
		return invalid("schedule must be weekday, weekend or tba")
	case !slices.Contains(siteBatchZones, b.Timezone):
		return invalid("time zone must be one of %s", strings.Join(siteBatchZones, ", "))
	case b.StartTime != nil && !clockPattern.MatchString(*b.StartTime),
		b.EndTime != nil && !clockPattern.MatchString(*b.EndTime):
		return invalid("class times must look like 18:00")
	case b.EndTime != nil && (b.StartTime == nil || *b.EndTime <= *b.StartTime):
		return invalid("end time needs a start time and must be after it")
	case b.NumberOfSessions < 1 || b.NumberOfSessions > maxSiteBatchSessions:
		return invalid("number of sessions must be between 1 and %d", maxSiteBatchSessions)
	case b.SessionHours <= 0 || b.SessionHours > 12 || math.IsNaN(b.SessionHours):
		return invalid("hours per session must be more than 0 and at most 12")
	case b.CoachingFee != nil && (*b.CoachingFee < 0 || *b.CoachingFee > 100000 || math.IsNaN(*b.CoachingFee)):
		return invalid("coaching fee must be between 0 and 100000")
	case !slices.Contains([]string{"interest", "open", "closed"}, b.Status):
		return invalid("status must be interest, open or closed")
	case b.Status == "open" && b.StartDate == nil:
		return invalid("registration can open only once the start date is confirmed")
	case b.Status == "open" && (len(b.DaysOfWeek) == 0 || b.StartTime == nil || b.EndTime == nil):
		return invalid("registration open needs class days and a start and end time")
	// The website shows EST as PT + 2 hours (Vipin's rule), so a PT class must end by 22:00.
	case b.Timezone == "America/Vancouver" && b.StartTime != nil && b.EndTime != nil && (*b.StartTime >= "22:00" || *b.EndTime > "22:00"):
		return invalid("Pacific class time must start before 22:00 and end by 22:00, so the EST time stays on the same day")
	}

	// Days in week order, each once.
	days := []string{}
	for _, d := range weekdays {
		if slices.ContainsFunc(b.DaysOfWeek, func(x string) bool { return strings.EqualFold(strings.TrimSpace(x), d) }) {
			days = append(days, d)
		}
	}
	if len(days) != len(b.DaysOfWeek) {
		return invalid("days must be distinct day names, like Saturday")
	}
	b.DaysOfWeek = days

	dates := []string{}
	for _, d := range b.SessionDates {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !isDate(d) {
			return invalid("class dates must be dates (YYYY-MM-DD)")
		}
		if len(dates) > 0 && d <= dates[len(dates)-1] {
			return invalid("class dates must be in order, each once")
		}
		dates = append(dates, d)
	}
	b.SessionDates = dates
	if len(dates) > 0 {
		if len(dates) != b.NumberOfSessions {
			return invalid("list %d class dates, one per session, or none", b.NumberOfSessions)
		}
		if b.StartDate == nil || dates[0] != *b.StartDate {
			return invalid("the first class date must be the start date")
		}
	}
	if b.ShowSchedule && (b.StartDate == nil || len(days) == 0) {
		return invalid("publishing the class schedule needs a start date and the class days")
	}
	return nil
}
