-- response_at remains Core acceptance time, including pre-upgrade rows.
-- Never infer a device-result observation time from those legacy timestamps.
ALTER TABLE ios_compliance_scans ADD COLUMN observed_at TIMESTAMPTZ;
-- due_since retains the oldest unmet obligation for overdue reporting;
-- required_at is the latest obligation coalesced into the pending check.
ALTER TABLE ios_compliance_enrollments ADD COLUMN required_at TIMESTAMPTZ;

-- Existing presence, incidents, seeds and watermarks remain intact. Obtain one
-- trustworthy current observation before claiming a successful check again.
UPDATE ios_compliance_enrollments SET last_success_at=NULL,freshness='unknown',
 follow_up=true,reconcile_at=now(),due_since=COALESCE(due_since,now()),required_at=now()
 WHERE ended_at IS NULL AND (last_sequence>0 OR due_since IS NOT NULL);
