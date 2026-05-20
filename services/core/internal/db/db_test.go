package db

import (
	"strings"
	"testing"
)

func TestInitWithNoURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")

	err := Init()
	if err == nil {
		t.Fatal("Expected error when DATABASE_URL is not set, got nil")
	}
	if !strings.Contains(err.Error(), "DATABASE_URL not set") {
		t.Errorf("Expected 'DATABASE_URL not set' error, got: %v", err)
	}
}

func TestInitWithInvalidURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "not-a-valid-url")

	err := Init()
	if err == nil {
		t.Fatal("Expected error with invalid DSN, got nil")
	}
}
