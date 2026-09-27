package api

import (
	"context"
	"time"
)

func complianceSystemEvidence(ctx context.Context) ([]mdmIncidentEvidence, error) {
	// A queued retry cannot erase the latest terminal failure. Transport/reader
	// failures on an outstanding required command are also explicit technical evidence.
	rows, err := dbForContext(ctx).Query(ctx, `SELECT c.device_id,d.student_id,c.command_uuid,c.technical_failure,e.due_since IS NOT NULL
 FROM (SELECT DISTINCT ON(device_id,generation) device_id,generation,command_uuid,technical_failure
 FROM ios_compliance_scans WHERE technical_failure OR response_at IS NOT NULL
 ORDER BY device_id,generation,sequence DESC) c
 JOIN devices d ON d.id=c.device_id AND d.ios_enrollment_generation=c.generation
 JOIN ios_compliance_enrollments e ON e.device_id=c.device_id AND e.generation=c.generation
 WHERE d.removed_at IS NULL AND e.ended_at IS NULL AND c.technical_failure`)
	if err != nil {
		return nil, err
	}
	var all []mdmIncidentEvidence
	for rows.Next() {
		var e mdmIncidentEvidence
		var failed bool
		if err = rows.Scan(&e.device, &e.student, &e.command, &failed, &e.impacted); err != nil {
			rows.Close()
			return nil, err
		}
		e.request = "InstalledApplicationList"
		e.state = CommandStateFailed
		all = append(all, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	result := []mdmIncidentEvidence{}
	for _, e := range all {
		policy, _, err := compliancePolicy(ctx, e.device, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		if len(policy) == 0 || IsDevMode(ctx, e.device) {
			continue
		}
		active, err := isStudentInActiveHours(ctx, e.student)
		if err != nil {
			return nil, err
		}
		e.impacted = e.impacted && active
		result = append(result, e)
	}
	return result, nil
}
