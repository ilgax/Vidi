package db

import (
	"os"
	"strings"
	"testing"
)

func TestInitWithNoURL(t *testing.T) {
	// Temporarily clear environment variable
	oldURL := os.Getenv("DATABASE_URL")
	if err := os.Setenv("DATABASE_URL", ""); err != nil {
		t.Fatalf("failed to set env: %v", err)
	}
	defer func() { _ = os.Setenv("DATABASE_URL", oldURL) }()

	err := Init()
	if err == nil {
		t.Fatal("Expected error when DATABASE_URL is not set, got nil")
	}
	if !strings.Contains(err.Error(), "DATABASE_URL not set") {
		t.Errorf("Expected 'DATABASE_URL not set' error, got: %v", err)
	}
}

func TestInitWithInvalidURL(t *testing.T) {
	// Temporarily set a completely invalid DSN
	oldURL := os.Getenv("DATABASE_URL")
	if err := os.Setenv("DATABASE_URL", "not-a-valid-url"); err != nil {
		t.Fatalf("failed to set env: %v", err)
	}
	defer func() { _ = os.Setenv("DATABASE_URL", oldURL) }()

	err := Init()
	if err == nil {
		t.Fatal("Expected error with invalid DSN, got nil")
	}
}
