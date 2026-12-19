-- The announcement bar at the top of every page of the public website. One row (id = 1).
-- source 'manual' shows the text below; 'cohorts' names the next open batch from site_batches
-- (or a neutral "Upcoming Batches" message when there is none).
CREATE TABLE site_banner (
    id smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled boolean NOT NULL DEFAULT false,
    source text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'cohorts')),
    badge text NOT NULL DEFAULT '' CHECK (length(badge) <= 28),
    title text NOT NULL DEFAULT '' CHECK (length(title) <= 40),
    message text NOT NULL DEFAULT '' CHECK (length(message) <= 120),
    link_label text NOT NULL DEFAULT '' CHECK (length(link_label) <= 40),
    -- An internal path ("/upcoming-batches") or a full https:// URL; '' = no link.
    link_href text NOT NULL DEFAULT '' CHECK (link_href = '' OR link_href ~ '^(/|https://)'),
    dismissible boolean NOT NULL DEFAULT true,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT enabled OR source = 'cohorts' OR message <> '')
);

CREATE TRIGGER site_banner_set_updated_at
    BEFORE UPDATE ON site_banner
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- What the website's config/feature-flags.json showed when this table was made.
INSERT INTO site_banner (enabled, source, badge, title, message, link_label, link_href, dismissible)
VALUES (true, 'manual', '', 'Live Online Group Coaching', 'IFC · CSC · CIRE · LLQP', 'View Upcoming Batches',
        '/upcoming-batches', false);
