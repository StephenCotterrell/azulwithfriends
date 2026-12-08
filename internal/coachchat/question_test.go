package coachchat

import (
	"strings"
	"testing"
)

func TestNormalizeBoardQuestions(t *testing.T) {
	for input, want := range map[string]string{
		" Why this line? ":                            "why this line",
		"What’s the bot’s best reply?":                "what is the bot best reply",
		"Doesn't row 3 fill?":                         "does not row 3 fill",
		"How much does the first-player marker cost?": "how much does the first player marker cost",
		"If I take blue, will I score 6 points?":      "if i take blue will i score 6 points",
	} {
		if got, ok := NormalizeQuestion(input); !ok || got != want {
			t.Errorf("NormalizeQuestion(%q) = %q, %t; want %q", input, got, ok, want)
		}
	}
	for _, input := range []string{
		"", "?!", "Why, Stephen?", "https://example.test/room/abc", "user_PrivateTester",
		"tester@example.test", "3d0f9149-c713-4c8b-8427-d4ce611824b5", "tile.why",
		"0123", "200", strings.Repeat("why ", 81), string([]byte{0xff}),
	} {
		if _, ok := NormalizeQuestion(input); ok {
			t.Errorf("unexpectedly accepted %q", input)
		}
	}
}
