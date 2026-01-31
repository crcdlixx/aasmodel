package proxy

import (
	"encoding/json"
)

func rewriteJSONModel(b []byte, alias string) ([]byte, bool) {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false
	}
	if _, ok := m["model"]; !ok {
		return nil, false
	}
	m["model"] = alias
	out, err := json.Marshal(m)
	if err != nil {
		return nil, false
	}
	return out, true
}
