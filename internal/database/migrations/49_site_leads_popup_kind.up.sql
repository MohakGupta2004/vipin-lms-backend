-- The website's enquiry pop-up sends its own lead kind, so the admin can tell those leads apart.
ALTER TABLE site_leads DROP CONSTRAINT IF EXISTS site_leads_kind_check;
ALTER TABLE site_leads ADD CONSTRAINT site_leads_kind_check
    CHECK (kind IN ('masterclass', 'diagnostic', 'contact', 'firms', 'newsletter', 'interest', 'popup'));
