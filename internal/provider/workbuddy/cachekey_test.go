package workbuddy

import "testing"

func TestInjectPromptCacheKey(t *testing.T) {
	obj := map[string]any{"model": "m"}
	injectPromptCacheKey(obj, "b20df40f-4b61-4f48-a177-72289f91defb", "")
	key, ok := obj["prompt_cache_key"].(string)
	if !ok || key == "" {
		t.Fatalf("???: %v", obj)
	}
	if len(key) < 10 || key[:5] != "wb2a-" {
		t.Fatalf("key ????: %q", key)
	}
	t.Logf("key=%s", key)
}
