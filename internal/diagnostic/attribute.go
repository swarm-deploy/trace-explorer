package diagnostic

import (
	"regexp"
	"strconv"
	"strings"

	common "go.opentelemetry.io/proto/otlp/common/v1"
)

var (
	camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	credential    = regexp.MustCompile(`(?i)(^|[^\pL\pN])(authorization|credentials?|password|passwd|secret|cookies?|token|(?:api|access|private)[._ -]?key)([^\pL\pN]|$)|\b(?:bearer|basic)\s+|^(?:sk-|gh[pousr]_|github_pat_|eyJ[A-Za-z0-9_-]+\.)`)
	rawQuery      = regexp.MustCompile(`(?i)\b(select|exec|drop|alter|truncate|grant|revoke|insert\s+into|delete\s+from|create\s+table|update\s+.+\s+set)\s+`)
	privateKey    = regexp.MustCompile(`(?i)(^|[^\pL\pN])(auth|headers?|session|dsn|connection[._-]?string|traceql|statement|sql|stacktrace|payload)([^\pL\pN]|$)|(^|[.:_/-])((url|uri)([._-]?full)?|query|query[._-]text|body([._-]content)?)$`)
	modelPayload  = regexp.MustCompile(`(?i)^gen_ai\.((request\.)?prompts?|completions?|system_instructions|(input|output|request)\.messages|tool\.(definitions|call\.(arguments|result)))(\.|$)`)
	queryKey      = regexp.MustCompile(`(?i)(^|[_.\-/])(endpoint|query|q)([_.\-/]|$)`)
)

// SensitiveText identifies recognizable credentials and SQL in untrusted text.
func SensitiveText(s string) bool {
	return credential.MatchString(s) || rawQuery.MatchString(s)
}

// SensitiveFilterKey also rejects components that are unsafe in backend queries.
func SensitiveFilterKey(key string) bool {
	parts := camelBoundary.ReplaceAllString(key, "$1.$2")
	return queryKey.MatchString(parts) || sensitiveKey(parts)
}

func sensitiveKey(parts string) bool {
	return privateKey.MatchString(parts) || SensitiveText(parts) || modelPayload.MatchString(parts) || strings.Contains(parts, "://")
}

// AttributeValue formats scalar telemetry for the browser and compressed
// views. Search syntax and semantic grouping are independent of display.
func AttributeValue(a *common.KeyValue) (string, bool) {
	key := a.GetKey()
	// Match complete components, including accessToken and clientSecret.
	if key == "" || sensitiveKey(camelBoundary.ReplaceAllString(key, "$1.$2")) {
		return "", false
	}
	switch v := a.GetValue().GetValue().(type) {
	case *common.AnyValue_StringValue:
		if key == "exception.message" || key == "error.message" {
			d := Diagnosis(v.StringValue)
			return d, d != ""
		}
		if SensitiveText(v.StringValue) || strings.Contains(v.StringValue, "://") {
			return "", false
		}
		return v.StringValue, true
	case *common.AnyValue_BoolValue:
		return strconv.FormatBool(v.BoolValue), true
	case *common.AnyValue_IntValue:
		return strconv.FormatInt(v.IntValue, 10), true
	case *common.AnyValue_DoubleValue:
		return strconv.FormatFloat(v.DoubleValue, 'g', -1, 64), true
	default:
		// Nested and binary payloads are not scalar attributes.
		return "", false
	}
}
