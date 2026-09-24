package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
)

type activityScopeKey struct{}
type activityScope struct{ Device, Student, Group *uuid.UUID }

func parseActivityScope(r *http.Request) (activityScope, error) {
	var s activityScope
	for key, dst := range map[string]**uuid.UUID{"device_id": &s.Device, "student_id": &s.Student, "group_id": &s.Group} {
		if raw := r.URL.Query().Get(key); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				return s, fmt.Errorf("invalid activity scope")
			}
			*dst = &id
		}
	}
	return s, nil
}
func withActivityScope(ctx context.Context, s activityScope) context.Context {
	return context.WithValue(ctx, activityScopeKey{}, s)
}
func appendActivityScope(ctx context.Context, query string, args []any, studentColumn, deviceColumn string) (string, []any) {
	s, _ := ctx.Value(activityScopeKey{}).(activityScope)
	if s.Student != nil {
		args = append(args, *s.Student)
		query += fmt.Sprintf(" AND %s = $%d", studentColumn, len(args))
	}
	if s.Device != nil {
		args = append(args, *s.Device)
		if deviceColumn != "" {
			query += fmt.Sprintf(" AND %s = $%d", deviceColumn, len(args))
		} else {
			query += fmt.Sprintf(" AND EXISTS (SELECT 1 FROM devices scope_device WHERE scope_device.student_id = %s AND scope_device.id = $%d)", studentColumn, len(args))
		}
	}
	if s.Group != nil {
		args = append(args, *s.Group)
		query += fmt.Sprintf(" AND EXISTS (SELECT 1 FROM student_group_members gm JOIN student_groups g ON g.id=gm.group_id JOIN users owner_student ON owner_student.id=gm.student_id WHERE gm.student_id=%s AND g.id=$%d AND g.teacher_id=owner_student.created_by)", studentColumn, len(args))
	}
	return query, args
}

func activityScreenRange(r *http.Request, start, now time.Time) (time.Time, time.Time, error) {
	for key, dst := range map[string]*time.Time{"since": &start, "until": &now} {
		if raw := r.URL.Query().Get(key); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return start, now, fmt.Errorf("invalid activity date range")
			}
			*dst = parsed
		}
	}
	if !start.Before(now) || now.Sub(start) > 90*24*time.Hour {
		return start, now, fmt.Errorf("choose a date range of up to 90 days")
	}
	return start, now, nil
}

func optionalActivityRange(raw string, value time.Time) *time.Time {
	if raw == "" {
		return nil
	}
	return &value
}
