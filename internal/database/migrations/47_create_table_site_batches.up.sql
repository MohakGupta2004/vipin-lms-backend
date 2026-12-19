-- The group batches the public website lists on /upcoming-batches and on each course page.
-- One row per batch. A batch starts as planned (a month, no date) with an interest list, gets a
-- confirmed date, times and fee, then opens registration. Only published rows reach the website.
-- These are schedule records for the website, not LMS courses: an LMS batch (courses.batch_number)
-- holds the content and enrollments, and may not exist yet while a batch is only planned.
CREATE TABLE site_batches (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The public batch id, e.g. "ifc-we-2027-01": the website's cohort id, kept in enquiry links and leads.
    batch_id text NOT NULL UNIQUE CHECK (batch_id ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    -- Course slug on the website: ifc, csc-1, csc-2, cire, rse or llqp.
    course_slug text NOT NULL CHECK (course_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    title text NOT NULL CHECK (title <> ''),
    -- The confirmed first class. NULL while the batch is only planned.
    start_date date,
    -- "2027-01" while only the month is planned; ignored once start_date is set.
    planned_month text CHECK (planned_month ~ '^[0-9]{4}-(0[1-9]|1[0-2])$'),
    schedule_type text NOT NULL DEFAULT 'tba' CHECK (schedule_type IN ('weekday', 'weekend', 'tba')),
    -- Full English day names, e.g. {Saturday,Sunday}.
    days_of_week text[] NOT NULL DEFAULT '{}',
    start_time time,
    end_time time,
    timezone text NOT NULL DEFAULT 'America/Vancouver',
    number_of_sessions int NOT NULL CHECK (number_of_sessions > 0),
    session_hours numeric(4, 2) NOT NULL CHECK (session_hours > 0),
    -- CAD. NULL shows "Ask Vipin".
    coaching_fee numeric(10, 2) CHECK (coaching_fee >= 0),
    -- The real class dates, for schedules with breaks. Empty = worked out from start date and days.
    session_dates date[] NOT NULL DEFAULT '{}',
    show_schedule boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'interest' CHECK (status IN ('interest', 'open', 'closed')),
    published boolean NOT NULL DEFAULT false,
    -- Shown in the hero of /upcoming-batches.
    featured boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (end_time IS NULL OR (start_time IS NOT NULL AND end_time > start_time)),
    CHECK (status <> 'open' OR start_date IS NOT NULL)
);

CREATE INDEX site_batches_course_slug_idx ON site_batches (course_slug);

CREATE TRIGGER site_batches_set_updated_at
    BEFORE UPDATE ON site_batches
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- The batches the website listed before this table existed (client redline, December 2026).
INSERT INTO site_batches (batch_id, course_slug, title, start_date, planned_month, schedule_type, days_of_week,
                          start_time, end_time, timezone, number_of_sessions, session_hours, show_schedule,
                          status, published, featured)
VALUES
    ('ifc-we-2027-01', 'ifc', 'IFC – Weekend Batch', '2027-01-02', NULL, 'weekend', '{Saturday,Sunday}',
     '09:00', '11:00', 'America/Vancouver', 10, 2, true, 'open', true, true),
    ('cire-next', 'cire', 'CIRE – Weekend Batch', NULL, '2027-01', 'weekend', '{}',
     NULL, NULL, 'America/Vancouver', 9, 2, false, 'interest', true, false),
    ('llqp-next', 'llqp', 'LLQP – January Batch', NULL, '2027-01', 'tba', '{}',
     NULL, NULL, 'America/Vancouver', 11, 2, false, 'interest', true, false);
