// Package diagnostic formats recorded OTLP values without classifying their contents.
package diagnostic

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"

	common "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// AttributeValue returns display text and the scalar type for exact searches.
// Nested values retain their OTLP JSON representation. Bytes are base64.
func AttributeValue(a *common.KeyValue) (string, string) {
	switch v := a.GetValue().GetValue().(type) {
	case *common.AnyValue_StringValue:
		return v.StringValue, "string"
	case *common.AnyValue_IntValue:
		return strconv.FormatInt(v.IntValue, 10), "int"
	case *common.AnyValue_DoubleValue:
		return strconv.FormatFloat(v.DoubleValue, 'g', -1, 64), "double"
	case *common.AnyValue_BoolValue:
		return strconv.FormatBool(v.BoolValue), "bool"
	case *common.AnyValue_BytesValue:
		return base64.StdEncoding.EncodeToString(v.BytesValue), ""
	default:
		raw, _ := protojson.Marshal(a.GetValue())
		// protojson may vary insignificant whitespace between builds.
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return string(raw), ""
		}
		return compact.String(), ""
	}
}
