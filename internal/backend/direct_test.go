package backend

import "testing"

func TestNativeOrigin(t *testing.T) {
	for _, pair := range [][2]string{
		{Anthropic, "https://API.OPENAI.COM./v1"},
		{Gemini, "https://api.anthropic.com:443/v1"},
		{Anthropic, "https://generativelanguage.googleapis.com/v1beta"},
		{Gemini, "https://api.openai.com/v1"},
	} {
		if _, err := Direct(pair[1], "key", Route{Protocol: pair[0]}); err == nil {
			t.Fatal("accepted vendor mismatch", pair)
		}
	}
}
