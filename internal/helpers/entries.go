package helpers

import "strings"

// TrimEntries strips surrounding whitespace from each entry and drops the blanks a
// trailing or doubled separator leaves behind. It returns nil when nothing is left.
func TrimEntries(values []string) []string {
	var trimmed []string
	for _, v := range values {
		if entry := strings.TrimSpace(v); entry != "" {
			trimmed = append(trimmed, entry)
		}
	}
	return trimmed
}
