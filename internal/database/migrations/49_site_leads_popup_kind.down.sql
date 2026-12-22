-- Pop-up leads have the same fields as contact leads, so keep them as contact leads.
UPDATE site_leads SET kind = 'contact' WHERE kind = 'popup';
ALTER TABLE site_leads DROP CONSTRAINT IF EXISTS site_leads_kind_check;
ALTER TABLE site_leads ADD CONSTRAINT site_leads_kind_check
    CHECK (kind IN ('masterclass', 'diagnostic', 'contact', 'firms', 'newsletter', 'interest'));
