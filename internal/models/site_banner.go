package models

import (
	"context"
	"database/sql"
	"time"
)

// SiteBanner is the announcement bar at the top of every page of the public website.
// Source "manual" shows Badge, Title, Message and the link as written; "cohorts" names the next open batch.
type SiteBanner struct {
	Enabled     bool      `json:"enabled"`
	Source      string    `json:"source"`
	Badge       string    `json:"badge"`
	Title       string    `json:"title"`
	Message     string    `json:"message"`
	LinkLabel   string    `json:"linkLabel"`
	LinkHref    string    `json:"linkHref"`
	Dismissible bool      `json:"dismissible"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

const siteBannerColumns = `enabled, source, badge, title, message, link_label, link_href, dismissible, updated_at`

func scanSiteBanner(row interface{ Scan(...any) error }) (*SiteBanner, error) {
	var b SiteBanner
	if err := row.Scan(&b.Enabled, &b.Source, &b.Badge, &b.Title, &b.Message, &b.LinkLabel, &b.LinkHref,
		&b.Dismissible, &b.UpdatedAt); err != nil {
		return nil, err
	}
	return &b, nil
}

type SiteBannerRepository struct {
	db *sql.DB
}

func NewSiteBannerRepository(db *sql.DB) *SiteBannerRepository {
	return &SiteBannerRepository{db: db}
}

// Get returns the banner; a site that never saved one gets the table defaults (off).
func (r *SiteBannerRepository) Get(ctx context.Context) (*SiteBanner, error) {
	b, err := scanSiteBanner(r.db.QueryRowContext(ctx, `SELECT `+siteBannerColumns+` FROM site_banner WHERE id = 1`))
	if err == sql.ErrNoRows {
		return &SiteBanner{Source: "manual", Dismissible: true}, nil
	}
	return b, err
}

// Save replaces the banner and returns it as stored.
func (r *SiteBannerRepository) Save(ctx context.Context, b *SiteBanner) (*SiteBanner, error) {
	return scanSiteBanner(r.db.QueryRowContext(ctx, `
		INSERT INTO site_banner (id, enabled, source, badge, title, message, link_label, link_href, dismissible)
		VALUES (1, $1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, source = EXCLUDED.source, badge = EXCLUDED.badge,
		    title = EXCLUDED.title, message = EXCLUDED.message, link_label = EXCLUDED.link_label,
		    link_href = EXCLUDED.link_href, dismissible = EXCLUDED.dismissible
		RETURNING `+siteBannerColumns,
		b.Enabled, b.Source, b.Badge, b.Title, b.Message, b.LinkLabel, b.LinkHref, b.Dismissible))
}
