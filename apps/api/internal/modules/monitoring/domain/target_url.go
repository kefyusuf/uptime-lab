package domain

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// MaxTargetURLBytes bounds a monitor target URL. It stays well below the
// 16384-byte HTTP edit/create body budgets and the 245760-byte inventory
// response budget, so a stored target can never poison inventory reads.
const MaxTargetURLBytes = 8192

// TargetURL is the validated HTTP(S) target registered for a monitor.
//
// Validation here is syntactic product validation only. It does not establish
// that the target is safe to access from the future execution plane.
type TargetURL struct {
	raw string
}

// NewTargetURL validates a monitor target while preserving the accepted input.
func NewTargetURL(raw string) (TargetURL, error) {
	if raw == "" || len(raw) > MaxTargetURLBytes {
		return TargetURL{}, ErrInvalidTargetURL
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return TargetURL{}, ErrInvalidTargetURL
	}
	// Any fragment marker (including a bare trailing '#') is meaningless for a
	// probe target and must not be silently dropped.
	if strings.ContainsRune(raw, '#') {
		return TargetURL{}, ErrInvalidTargetURL
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return TargetURL{}, fmt.Errorf("%w: %v", ErrInvalidTargetURL, err)
	}

	if !parsed.IsAbs() ||
		(!strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https")) {
		return TargetURL{}, ErrInvalidTargetURL
	}
	hostname := parsed.Hostname()
	if hostname == "" {
		return TargetURL{}, ErrInvalidTargetURL
	}
	if parsed.User != nil {
		return TargetURL{}, ErrInvalidTargetURL
	}
	if parsed.Fragment != "" {
		return TargetURL{}, ErrInvalidTargetURL
	}
	// IPv6 zone identifiers (e.g. fe80::1%25eth0) name a local interface and
	// are never valid remote probe targets.
	if strings.Contains(parsed.Host, "%") {
		return TargetURL{}, ErrInvalidTargetURL
	}
	if port := parsed.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return TargetURL{}, ErrInvalidTargetURL
		}
	}
	if !validHostname(hostname) {
		return TargetURL{}, ErrInvalidTargetURL
	}

	return TargetURL{raw: raw}, nil
}

// validHostname accepts DNS names and IP literals only. A dotted-quad whose
// parts are all numeric must be a real IPv4 address (each octet <= 255);
// other all-numeric dotted forms are rejected instead of being treated as
// DNS names.
func validHostname(hostname string) bool {
	if strings.Contains(hostname, ":") {
		return true // IPv6 literal; url.Parse already validated its form.
	}
	parts := strings.Split(hostname, ".")
	allNumeric := len(parts) == 4
	for _, part := range parts {
		if part == "" {
			return false
		}
		if allNumeric {
			for _, r := range part {
				if r < '0' || r > '9' {
					allNumeric = false
				}
			}
		}
	}
	if !allNumeric {
		return true
	}
	for _, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value > 255 {
			return false
		}
	}
	return true
}

// String returns the exact accepted target string.
func (target TargetURL) String() string {
	return target.raw
}

func (target TargetURL) isZero() bool {
	return target.raw == ""
}
