package main

import (
	"testing"
)

func TestDummy(t *testing.T) {
	t.Parallel()
	// Dummy test to satisfy go test for the main package
	if false {
		t.Fail()
	}
}
