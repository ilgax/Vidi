package api

import "testing"

func TestWithDefaultLockImageKeepsTheLockOwnImage(t *testing.T) {
	custom := "https://res.cloudinary.com/demo/image/upload/vidi/lock-images/custom.jpg"
	fallback := "https://res.cloudinary.com/demo/image/upload/vidi/branding/default.jpg"

	got := withDefaultLockImage(&custom, TeacherBranding{LockImageURL: &fallback})

	if got == nil || *got != custom {
		t.Fatalf("lock image = %v, want the image chosen for this lock", got)
	}
}

func TestWithDefaultLockImageFallsBackToTeacherDefault(t *testing.T) {
	fallback := "https://res.cloudinary.com/demo/image/upload/vidi/branding/default.jpg"
	empty := ""

	for _, lockImage := range []*string{nil, &empty} {
		got := withDefaultLockImage(lockImage, TeacherBranding{LockImageURL: &fallback})
		if got == nil || *got != fallback {
			t.Fatalf("lock image = %v, want the teacher default", got)
		}
	}
}

func TestWithDefaultLockImageWithoutBrandingKeepsAppDefault(t *testing.T) {
	if got := withDefaultLockImage(nil, TeacherBranding{}); got != nil {
		t.Fatalf("lock image = %v, want nil so the app shows its bundled image", *got)
	}
}
