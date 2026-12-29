package tracev1_test

import (
	"encoding/json"
	"maps"
	"testing"

	pb "github.com/swarm-deploy/trace-explorer/pkg/grpc-api/traceexplorer/v1"
)

func TestAttributeFilters(t *testing.T) {
	var input map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"http.response.status_code":500,"shard":9007199254740993,"retry":false,"id":"001","ratio":0.5}`), &input); err != nil {
		t.Fatal(err)
	}
	values, types, err := pb.AttributeFilters(input)
	if err != nil || !maps.Equal(values, map[string]string{"http.response.status_code": "500", "shard": "9007199254740993", "retry": "false", "id": "001", "ratio": "0.5"}) || !maps.Equal(types, map[string]string{"http.response.status_code": "int", "shard": "int", "retry": "bool", "ratio": "double"}) {
		t.Fatalf("%v %v %v", values, types, err)
	}
	for _, bad := range []string{"null", "[]", "{}", "9223372036854775808"} {
		if _, _, err = pb.AttributeFilters(map[string]json.RawMessage{"key": []byte(bad)}); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
