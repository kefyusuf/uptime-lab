package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestNewTargetURLAcceptsSupportedAbsoluteURLs(t *testing.T) {
	tests := []string{
		"http://example.com",
		"https://example.com/path?x=1",
		"https://example.com:8443/path",
		"HTTPS://Example.COM/path",
		"https://example.com:65535/",
	}

	for _, raw := range tests {
		t.Run(raw, func(t *testing.T) {
			target, err := NewTargetURL(raw)
			if err != nil {
				t.Fatalf("NewTargetURL(%q) error = %v", raw, err)
			}
			if target.String() != raw {
				t.Fatalf("TargetURL.String() = %q, want original %q", target.String(), raw)
			}
		})
	}
}

func TestNewTargetURLRejectsInvalidTargets(t *testing.T) {
	tests := map[string]string{
		"missing scheme":       "example.com/path",
		"unsupported scheme":   "ftp://example.com/file",
		"missing hostname":     "https:///path",
		"embedded userinfo":    "https://user:secret@example.com/path",
		"fragment":             "https://example.com/path#fragment",
		"bare fragment":        "https://example.com/path#",
		"ipv6 zone identifier": "http://[fe80::1%25eth0]/",
		"port out of range":    "http://example.com:65536/",
		"port zero":            "http://example.com:0/",
		"invalid ipv4 octet":   "http://127.0.0.999/",
		"space in path":        "http://example.com/heal th",
		"space in query":       "http://example.com/?x=1 2",
		"overlong":             "https://example.com/" + strings.Repeat("a", MaxTargetURLBytes),
	}

	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := NewTargetURL(raw)
			if !errors.Is(err, ErrInvalidTargetURL) {
				t.Fatalf("NewTargetURL(%q) error = %v, want ErrInvalidTargetURL", raw, err)
			}
		})
	}
}

func TestNewTargetURLPreservesAcceptedInputWithoutLossyNormalization(t *testing.T) {
	raw := "https://Example.COM:8443/a/../b?x=1%202"
	target, err := NewTargetURL(raw)
	if err != nil {
		t.Fatalf("NewTargetURL() error = %v", err)
	}
	if got := target.String(); got != raw {
		t.Fatalf("TargetURL.String() = %q, want %q", got, raw)
	}
}
