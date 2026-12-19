package service

import (
	"context"
	"errors"
	"testing"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
)

func ptr[T any](v T) *T { return &v }

func validBatch() models.SiteBatch {
	return models.SiteBatch{
		BatchID: "ifc-we-2027-01", CourseSlug: "ifc", Title: "IFC – Weekend Batch",
		StartDate: ptr("2027-01-02"), ScheduleType: "weekend", DaysOfWeek: []string{"sunday", "Saturday"},
		StartTime: ptr("09:00"), EndTime: ptr("11:00"), NumberOfSessions: 10, SessionHours: 2,
		ShowSchedule: true, Status: "open", Published: true,
	}
}

func TestNormalizeSiteBatch(t *testing.T) {
	b := validBatch()
	b.PlannedMonth = ptr("  ")
	if err := normalizeSiteBatch(&b); err != nil {
		t.Fatalf("valid batch: %v", err)
	}
	if got := b.DaysOfWeek; len(got) != 2 || got[0] != "Saturday" || got[1] != "Sunday" {
		t.Errorf("days = %v, want [Saturday Sunday]", got)
	}
	if b.Timezone != "America/Vancouver" || b.PlannedMonth != nil {
		t.Errorf("defaults: timezone %q, planned month %v", b.Timezone, b.PlannedMonth)
	}

	bad := map[string]func(*models.SiteBatch){
		"open without date":     func(b *models.SiteBatch) { b.StartDate = nil; b.ShowSchedule = false },
		"unknown course":        func(b *models.SiteBatch) { b.CourseSlug = "cfp" },
		"bad batch id":          func(b *models.SiteBatch) { b.BatchID = "IFC Jan" },
		"end before start":      func(b *models.SiteBatch) { b.EndTime = ptr("08:00") },
		"repeated day":          func(b *models.SiteBatch) { b.DaysOfWeek = []string{"Saturday", "saturday"} },
		"misspelt day":          func(b *models.SiteBatch) { b.DaysOfWeek = []string{"Saturdy"} },
		"schedule without days": func(b *models.SiteBatch) { b.DaysOfWeek = nil },
		"wrong number of dates": func(b *models.SiteBatch) { b.SessionDates = []string{"2027-01-02", "2027-01-03"} },
		"bad month":             func(b *models.SiteBatch) { b.PlannedMonth = ptr("2027-13") },
		"zone outside Canada":   func(b *models.SiteBatch) { b.Timezone = "Europe/London" },
		"negative fee":          func(b *models.SiteBatch) { b.CoachingFee = ptr(-1.0) },
		"unknown status":        func(b *models.SiteBatch) { b.Status = "full" },
		"open without time":     func(b *models.SiteBatch) { b.StartTime = nil; b.EndTime = nil; b.ShowSchedule = false },
		"open without days":     func(b *models.SiteBatch) { b.DaysOfWeek = nil; b.ShowSchedule = false },
		"PT start too late":     func(b *models.SiteBatch) { b.StartTime = ptr("21:00"); b.EndTime = ptr("22:00") },
		"PT end too late":       func(b *models.SiteBatch) { b.EndTime = ptr("21:30") },
		"first date not start":  func(b *models.SiteBatch) { b.NumberOfSessions = 1; b.SessionDates = []string{"2027-01-03"} },
	}
	for name, change := range bad {
		b := validBatch()
		change(&b)
		if err := normalizeSiteBatch(&b); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
}

func TestSiteBatchAdminOnly(t *testing.T) {
	s := NewSiteBatchService(nil, nil)
	student := &models.User{Role: models.RoleStudent}
	if _, err := s.List(context.Background(), student); !errors.Is(err, ErrForbidden) {
		t.Errorf("List err = %v, want ErrForbidden", err)
	}
	if _, err := s.Create(context.Background(), student, validBatch()); !errors.Is(err, ErrForbidden) {
		t.Errorf("Create err = %v, want ErrForbidden", err)
	}
	if err := s.Delete(context.Background(), student, "x"); !errors.Is(err, ErrForbidden) {
		t.Errorf("Delete err = %v, want ErrForbidden", err)
	}
}
