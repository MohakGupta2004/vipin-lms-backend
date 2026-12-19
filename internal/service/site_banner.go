package service

import (
	"context"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/MohakGupta2004/vipin-lms-backend/internal/models"
)

type SiteBannerService struct {
	repo    *models.SiteBannerRepository
	website WebsiteRevalidator
}

// NewSiteBannerService: website is told after every save; nil means it is not told (hourly refresh only).
func NewSiteBannerService(repo *models.SiteBannerRepository, website WebsiteRevalidator) *SiteBannerService {
	if website == nil {
		website = NoopRevalidator{}
	}
	return &SiteBannerService{repo: repo, website: website}
}

// GetPublic is what the website reads; anyone may call it.
func (s *SiteBannerService) GetPublic(ctx context.Context) (*models.SiteBanner, error) {
	return s.repo.Get(ctx)
}

func (s *SiteBannerService) Get(ctx context.Context, user *models.User) (*models.SiteBanner, error) {
	if user.Role != models.RoleAdmin {
		return nil, ErrForbidden
	}
	return s.repo.Get(ctx)
}

func (s *SiteBannerService) Save(ctx context.Context, user *models.User, b models.SiteBanner) (*models.SiteBanner, error) {
	if user.Role != models.RoleAdmin {
		return nil, ErrForbidden
	}
	if err := normalizeSiteBanner(&b); err != nil {
		return nil, err
	}
	out, err := s.repo.Save(ctx, &b)
	if err == nil {
		// A banner built from batches follows the batches tag, which batch edits clear.
		s.website.Revalidate(WebsiteTagBanner)
	}
	return out, err
}

// oneLine trims s and folds line breaks and runs of spaces into single spaces: the bar is one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// normalizeSiteBanner applies the website's rules (lib/feature-flags.ts), so a saved bar always shows as written.
func normalizeSiteBanner(b *models.SiteBanner) error {
	b.Badge, b.Title, b.Message = oneLine(b.Badge), oneLine(b.Title), oneLine(b.Message)
	b.LinkLabel, b.LinkHref = oneLine(b.LinkLabel), strings.TrimSpace(b.LinkHref)
	if b.Source == "" {
		b.Source = "manual"
	}
	switch {
	case b.Source != "manual" && b.Source != "cohorts":
		return invalid("source must be manual or cohorts")
	case utf8.RuneCountInString(b.Badge) > 28:
		return invalid("badge must be 28 characters or fewer")
	case utf8.RuneCountInString(b.Title) > 40:
		return invalid("title must be 40 characters or fewer")
	case utf8.RuneCountInString(b.Message) > 120:
		return invalid("message must be 120 characters or fewer")
	case utf8.RuneCountInString(b.LinkLabel) > 40:
		return invalid("link text must be 40 characters or fewer")
	case b.Enabled && b.Source == "manual" && b.Message == "":
		return invalid("write a message, or turn the banner off")
	}
	if b.LinkHref != "" {
		u, err := url.Parse(b.LinkHref)
		internal := strings.HasPrefix(b.LinkHref, "/") && !strings.HasPrefix(b.LinkHref, "//")
		external := err == nil && u.Scheme == "https" && u.Host != ""
		if err != nil || (!internal && !external) || strings.ContainsAny(b.LinkHref, " \t") {
			return invalid("link must be a page of the site like /upcoming-batches, or a full https:// address")
		}
	}
	return nil
}
