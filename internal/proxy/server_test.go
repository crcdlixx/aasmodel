package proxy

import (
	"testing"

	"aasmodel/internal/config"
)

func TestPickWeighted(t *testing.T) {
	entries := []config.AliasEntry{
		{Upstream: "a", Model: "m1", Weight: 1},
		{Upstream: "b", Model: "m2", Weight: 3},
	}
	for i := 0; i < 100; i++ {
		e, err := pickWeighted(entries)
		if err != nil {
			t.Fatal(err)
		}
		if e.Upstream == "" || e.Model == "" {
			t.Fatalf("bad pick: %#v", e)
		}
	}
}

func TestRewriteJSONModel(t *testing.T) {
	in := []byte(`{"id":"x","model":"real","object":"test"}`)
	out, ok := rewriteJSONModel(in, "alias")
	if !ok {
		t.Fatal("expected ok")
	}
	if string(out) == string(in) {
		t.Fatal("expected rewrite")
	}
}

func TestExtractUsageTokens(t *testing.T) {
	b := []byte(`{"id":"x","usage":{"prompt_tokens":3,"completion_tokens":7}}`)
	toks, ok := extractUsageTokens(b)
	if !ok || toks != 10 {
		t.Fatalf("got (%v,%v), want (10,true)", toks, ok)
	}
}

func TestCostFromTokens(t *testing.T) {
	if got := costFromTokens(1, 10); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
	if got := costFromTokens(1000, 10); got != 10 {
		t.Fatalf("got %d, want 10", got)
	}
	if got := costFromTokens(1001, 10); got != 11 {
		t.Fatalf("got %d, want 11", got)
	}
}
