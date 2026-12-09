package main

import (
	"maps"
	"testing"
)

func TestPaidPracticeRequiresExplicitBoundedConfiguration(t *testing.T) {
	const prefix = "AZUL_PRACTICE_QUESTIONS_"
	settings := map[string]string{
		prefix + "ENABLED": "true", prefix + "USER_IDS": "user_First,user_Second",
		prefix + "GLOBAL_LIMIT": "12", prefix + "PER_ACCOUNT_LIMIT": "6",
		prefix + "OPENAI_KEY": "synthetic-unit-test-key",
	}
	config := func(t *testing.T, values map[string]string, ready, want bool) {
		t.Helper()
		questions, err := configuredPracticeQuestions(ready, func(k string) string {
			if k == "OPENAI_API_KEY" {
				t.Fatal("consulted an unrelated API key")
			}
			return values[k]
		})
		if (questions != nil) != want || (err != nil) != (!want && values[prefix+"ENABLED"] == "true") {
			t.Fatalf("unexpected paid configuration: armed=%v error=%v", questions != nil, err)
		}
	}
	config(t, settings, true, true)
	config(t, settings, false, false)
	for _, value := range []struct{ key, val string }{
		{"ENABLED", ""}, {"ENABLED", "yes"}, {"OPENAI_KEY", ""}, {"GLOBAL_LIMIT", ""}, {"GLOBAL_LIMIT", "0"}, {"GLOBAL_LIMIT", "13"},
		{"PER_ACCOUNT_LIMIT", ""}, {"PER_ACCOUNT_LIMIT", "1.5"}, {"PER_ACCOUNT_LIMIT", "7"},
		{"USER_IDS", ""}, {"USER_IDS", "user_A,user_B,user_C"}, {"USER_IDS", "user_A,user_A"},
		{"USER_IDS", "*"}, {"USER_IDS", "user_alpha,email@example.invalid"}, {"USER_IDS", "user_alpha,"},
	} {
		t.Run(value.key+"="+value.val, func(t *testing.T) {
			values := maps.Clone(settings)
			values[prefix+value.key] = value.val
			config(t, values, true, false)
		})
	}
}
