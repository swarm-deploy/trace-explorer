package tracev1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// AttributeFilters converts JSON scalar filters to the exact values and
// optional type hints used by SearchTraces. Keep strings such as "001" literal.
func AttributeFilters(input map[string]json.RawMessage) (map[string]string, map[string]string, error) {
	values := make(map[string]string, len(input))
	types := map[string]string{}
	for key, raw := range input {
		var value any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, nil, fmt.Errorf("attribute %q: %w", key, err)
		}
		switch v := value.(type) {
		case string:
			values[key] = v
		case bool:
			values[key], types[key] = strconv.FormatBool(v), "bool"
		case json.Number:
			if strings.ContainsAny(v.String(), ".eE") {
				n, err := v.Float64()
				if err != nil {
					return nil, nil, fmt.Errorf("attribute %q: %w", key, err)
				}
				values[key], types[key] = strconv.FormatFloat(n, 'g', -1, 64), "double"
			} else {
				if _, err := v.Int64(); err != nil {
					return nil, nil, fmt.Errorf("attribute %q: %w", key, err)
				}
				values[key], types[key] = v.String(), "int"
			}
		default:
			return nil, nil, fmt.Errorf("attribute %q requires a string, number or boolean", key)
		}
	}
	return values, types, nil
}
