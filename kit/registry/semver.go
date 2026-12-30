package registry

import (
	"fmt"
	"strconv"
	"strings"
)

type parsedSemver struct {
	major int
	minor int
	patch int
}

func parseSemver(v string) (parsedSemver, error) {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return parsedSemver{}, fmt.Errorf("invalid semver %q", v)
	}
	major, err := parseNonNegIntNoLeadingZero(parts[0])
	if err != nil {
		return parsedSemver{}, fmt.Errorf("invalid semver %q: %w", v, err)
	}
	minor, err := parseNonNegIntNoLeadingZero(parts[1])
	if err != nil {
		return parsedSemver{}, fmt.Errorf("invalid semver %q: %w", v, err)
	}
	patch, err := parseNonNegIntNoLeadingZero(parts[2])
	if err != nil {
		return parsedSemver{}, fmt.Errorf("invalid semver %q: %w", v, err)
	}
	return parsedSemver{major: major, minor: minor, patch: patch}, nil
}

func parseNonNegIntNoLeadingZero(s string) (int, error) {
	if s == "" {
		return 0, fmt.Errorf("empty numeric component")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("leading zero in %q", s)
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid numeric component %q", s)
	}
	return n, nil
}

func compareSemver(a, b parsedSemver) int {
	switch {
	case a.major != b.major:
		if a.major < b.major {
			return -1
		}
		return 1
	case a.minor != b.minor:
		if a.minor < b.minor {
			return -1
		}
		return 1
	case a.patch != b.patch:
		if a.patch < b.patch {
			return -1
		}
		return 1
	default:
		return 0
	}
}

func pickHighestVersion(versions []string, filterMajor *int) (string, error) {
	var best string
	var bestVer parsedSemver
	found := false

	for _, raw := range versions {
		trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "v")
		sv, err := parseSemver(trimmed)
		if err != nil {
			continue
		}
		if filterMajor != nil && sv.major != *filterMajor {
			continue
		}
		if !found || compareSemver(sv, bestVer) > 0 {
			best = trimmed
			bestVer = sv
			found = true
		}
	}
	if !found {
		if filterMajor != nil {
			return "", fmt.Errorf("no released version matching major %d", *filterMajor)
		}
		return "", fmt.Errorf("no released versions available")
	}
	return best, nil
}
