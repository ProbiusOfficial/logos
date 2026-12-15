// Package update implements Logos' incremental self-update protocol:
// manifest parsing, semantic version comparison, BSDIFF40 patches, resumable
// verified downloads and in-place executable replacement.
package update

import (
	"strconv"
	"strings"
)

// NormalizeVersion strips an optional leading "v", build metadata ("+...")
// and whitespace. Release patch keys use this form.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// BaseVersion is NormalizeVersion with pre-release suffix removed.
func BaseVersion(v string) string {
	v = NormalizeVersion(v)
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v = v[:i]
	}
	return v
}

// ParseVersion splits a version into numeric components and an optional
// pre-release suffix. Build metadata is ignored for ordering.
func ParseVersion(v string) (nums []int, pre string) {
	v = NormalizeVersion(v)
	if i := strings.IndexByte(v, '-'); i >= 0 {
		pre = v[i+1:]
		v = v[:i]
	}
	for _, part := range strings.Split(v, ".") {
		part = strings.TrimSpace(part)
		if part == "" {
			break
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			break
		}
		nums = append(nums, n)
	}
	return nums, pre
}

// CompareVersions returns -1 when a < b, 0 when equal and 1 when a > b.
// A pre-release ("-rc1") sorts before the matching release.
func CompareVersions(a, b string) int {
	na, pa := ParseVersion(a)
	nb, pb := ParseVersion(b)
	for i := 0; i < len(na) || i < len(nb); i++ {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case pa == pb:
		return 0
	case pa == "":
		return 1
	case pb == "":
		return -1
	case pa < pb:
		return -1
	default:
		return 1
	}
}
