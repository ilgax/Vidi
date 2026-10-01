package api

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TeacherBranding carries the images a teacher chose to replace the app's
// generic defaults. Nil fields keep the defaults bundled in the app.
type TeacherBranding struct {
	HomeImageURL     *string `json:"home_image_url"`
	LockImageURL     *string `json:"lock_image_url"`
	AppBlockImageURL *string `json:"app_block_image_url"`
	// LauncherIcon names a launcher icon bundled in the Android app.
	LauncherIcon *string `json:"launcher_icon"`
}

// teacherBrandingForDevice reads the branding of the teacher who owns the
// device's student. A teacher without branding, or a device that cannot show
// it (iPhones and iPads lock through MDM without images), yields an empty value.
func teacherBrandingForDevice(ctx context.Context, deviceID uuid.UUID) (TeacherBranding, error) {
	var branding TeacherBranding
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT b.home_image_url, b.lock_image_url, b.app_block_image_url, b.launcher_icon
		 FROM devices d
		 JOIN users s ON s.id = d.student_id
		 LEFT JOIN teacher_branding b ON b.teacher_id = s.created_by
		 WHERE d.id = $1 AND d.platform = 'android'`,
		deviceID,
	).Scan(&branding.HomeImageURL, &branding.LockImageURL, &branding.AppBlockImageURL, &branding.LauncherIcon)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeacherBranding{}, nil
	}
	if err != nil {
		return TeacherBranding{}, err
	}
	return branding, nil
}

// withDefaultLockImage keeps an image chosen for this specific lock and only
// falls back to the teacher's default lock image when the lock has none.
func withDefaultLockImage(lockImageURL *string, branding TeacherBranding) *string {
	if lockImageURL != nil && *lockImageURL != "" {
		return lockImageURL
	}
	return branding.LockImageURL
}
