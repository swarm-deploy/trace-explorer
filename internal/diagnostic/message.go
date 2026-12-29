// Package diagnostic extracts safe evidence for human and assistant views.
package diagnostic

import (
	"regexp"
	"strings"
)

var (
	notNull = regexp.MustCompile(`\bnot[- ]null\b|\bsqlstate[ :=]*23502\b|^23502$`)
	unique  = regexp.MustCompile(`\bunique constraint\b|\bsqlstate[ :=]*23505\b|^23505$`)
)

// Diagnosis reduces free-form status and exception messages to known labels.
// Unrecognized messages yield an empty string.
func Diagnosis(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ToLower(s)
	switch {
	case notNull.MatchString(s):
		return "NOT NULL constraint"
	case unique.MatchString(s):
		return "unique constraint"
	case strings.Contains(s, "foreign key constraint"):
		return "foreign key constraint"
	case strings.Contains(s, "deadline exceeded"):
		return "deadline exceeded"
	case strings.Contains(s, "connection refused"):
		return "connection refused"
	}
	return ""
}
