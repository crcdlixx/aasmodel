package config

import (
	"encoding/json"
	"fmt"
)

type AliasConfig struct {
	Group            string        `json:"group,omitempty"`
	Targets          []AliasEntry  `json:"targets,omitempty"`
	PricePer1KTokens int64         `json:"price_per_1k_tokens,omitempty"`
	Meta             AliasMetaInfo `json:"meta,omitempty"`
}

type AliasMetaInfo struct {
	Description string `json:"description,omitempty"`
}

type Aliases map[string]AliasConfig

func (a *Aliases) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		*a = Aliases{}
		return nil
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("aliases must be object: %w", err)
	}

	out := make(Aliases, len(raw))
	for name, v := range raw {
		// Legacy: aliases.<name> is an array of targets
		var legacy []AliasEntry
		if err := json.Unmarshal(v, &legacy); err == nil {
			out[name] = AliasConfig{Targets: legacy}
			continue
		}

		var cfg AliasConfig
		if err := json.Unmarshal(v, &cfg); err != nil {
			return fmt.Errorf("invalid alias %q: %w", name, err)
		}
		out[name] = cfg
	}
	*a = out
	return nil
}
