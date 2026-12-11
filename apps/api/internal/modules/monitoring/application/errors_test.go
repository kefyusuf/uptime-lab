package application

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSanitizedErrorLabel(t *testing.T) {
	if got := SanitizedErrorLabel(nil); got != "none" {
		t.Fatalf("nil label = %q, want none", got)
	}
	if got := SanitizedErrorLabel(ErrPersistence); got != "persistence" {
		t.Fatalf("persistence label = %q, want persistence", got)
	}
	if got := SanitizedErrorLabel(fmt.Errorf("wrap: %w", ErrPersistence)); got != "persistence" {
		t.Fatalf("wrapped persistence label = %q, want persistence", got)
	}

	secret := "password=secret host=db.internal target=https://example.com/?token=1"
	label := SanitizedErrorLabel(fmt.Errorf("driver failed: %w", errors.New(secret)))
	if strings.Contains(label, "secret") || strings.Contains(label, "db.internal") || strings.Contains(label, "example.com") {
		t.Fatalf("label leaked error message content: %q", label)
	}
	if label == "" || label == "error" {
		t.Fatalf("label = %q, want a concrete type label", label)
	}
}
