package proxy

import "encoding/json"

type usageEnvelope struct {
	Usage usageFields `json:"usage"`
}

type usageFields struct {
	TotalTokens      int64 `json:"total_tokens"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
}

func extractUsageTokens(b []byte) (int64, bool) {
	var env usageEnvelope
	if err := json.Unmarshal(b, &env); err != nil {
		return 0, false
	}
	if env.Usage.TotalTokens > 0 {
		return env.Usage.TotalTokens, true
	}
	if env.Usage.InputTokens+env.Usage.OutputTokens > 0 {
		return env.Usage.InputTokens + env.Usage.OutputTokens, true
	}
	if env.Usage.PromptTokens+env.Usage.CompletionTokens > 0 {
		return env.Usage.PromptTokens + env.Usage.CompletionTokens, true
	}
	return 0, false
}

func costFromTokens(tokens int64, pricePer1K int64) int64 {
	if tokens <= 0 || pricePer1K <= 0 {
		return 0
	}
	// ceil(tokens * pricePer1K / 1000)
	return (tokens*pricePer1K + 999) / 1000
}
