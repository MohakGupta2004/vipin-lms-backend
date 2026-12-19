package service

import (
	"context"
	"errors"
	"testing"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
)

func TestNormalizeSiteBanner(t *testing.T) {
	b := models.SiteBanner{Enabled: true, Title: "  Live Online\nGroup Coaching ", Message: "IFC · CSC · CIRE · LLQP",
		LinkLabel: "View Upcoming Batches", LinkHref: " /upcoming-batches "}
	if err := normalizeSiteBanner(&b); err != nil {
		t.Fatalf("valid banner: %v", err)
	}
	if b.Title != "Live Online Group Coaching" || b.LinkHref != "/upcoming-batches" || b.Source != "manual" {
		t.Errorf("normalized = %+v", b)
	}

	bad := map[string]models.SiteBanner{
		"on without message": {Enabled: true, Source: "manual"},
		"unknown source":     {Source: "news"},
		"long title":         {Title: "This title is far too long for the top banner bar"},
		"http link":          {LinkHref: "http://example.com"},
		"protocol-relative":  {LinkHref: "//evil.example"},
		"javascript link":    {LinkHref: "javascript:alert(1)"},
	}
	for name, b := range bad {
		if err := normalizeSiteBanner(&b); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
	// Off, or built from batches, needs no message.
	for _, b := range []models.SiteBanner{{Enabled: false}, {Enabled: true, Source: "cohorts"}} {
		if err := normalizeSiteBanner(&b); err != nil {
			t.Errorf("%+v: %v", b, err)
		}
	}
	// 28 characters with a multi-byte "·" is still allowed.
	b2 := models.SiteBanner{Badge: "IFC · CSC · CIRE · LLQP · RS"}
	if err := normalizeSiteBanner(&b2); err != nil {
		t.Errorf("28-character badge: %v", err)
	}
}

func TestSiteBannerAdminOnly(t *testing.T) {
	s := NewSiteBannerService(nil, nil)
	student := &models.User{Role: models.RoleStudent}
	if _, err := s.Get(context.Background(), student); !errors.Is(err, ErrForbidden) {
		t.Errorf("Get err = %v, want ErrForbidden", err)
	}
	if _, err := s.Save(context.Background(), student, models.SiteBanner{}); !errors.Is(err, ErrForbidden) {
		t.Errorf("Save err = %v, want ErrForbidden", err)
	}
}
