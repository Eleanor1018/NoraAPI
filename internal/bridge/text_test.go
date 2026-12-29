package bridge

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestNativeTextHistory(t *testing.T) {
	want := turn.Request{Model: "authorized", Instructions: "first\nsecond", Input: []json.RawMessage{
		turn.TextMessage("user", "你好"),
		turn.TextMessage("assistant", "a\nb"),
		turn.TextMessage("user", " @local\n"),
	}}
	got, streaming, err := DecodeAnthropicText([]byte(`{
		"model":"alias","stream":true,"max_tokens":100,
		"system":[{"type":"text","text":"first"},{"type":"text","text":"second"}],
		"messages":[{"role":"user","content":"你好"},
			{"role":"assistant","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]},
			{"role":"user","content":" @local\n"}]
	}`), want.Model)
	if err != nil || !streaming || !reflect.DeepEqual(got, want) {
		t.Fatalf("Messages: %+v, stream %t, %v", got, streaming, err)
	}
	got, err = DecodeGeminiText([]byte(`{
		"system_instruction":{"parts":[{"text":"first"},{"text":"second"}]},
		"generation_config":{"response_modalities":["TEXT"],"max_output_tokens":100},
		"contents":[{"parts":[{"text":"你好"}]},
			{"role":"model","parts":[{"text":"a"},{"text":"b"}]},
			{"role":"user","parts":[{"text":" @local\n"}]}]
	}`), want.Model)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("generateContent: %+v, %v", got, err)
	}
}

func TestAnthropicTextRejectsLossyFields(t *testing.T) {
	const user = `{"role":"user","content":"hello"}`
	for _, fields := range []string{
		`"tools":[{"name":"read","input_schema":{"type":"object"}}]`,
		`"tool_choice":{"type":"auto"}`, `"mcp_servers":[{}]`, `"thinking":{"type":"enabled"}`,
		`"output_config":{"effort":"low"}`, `"max_tokens":0`, `"temperature":0`, `"stop_sequences":["."]`,
		`"system":[{"type":"image"}]`, `"system":[{"type":"text","text":"ok","source":{}}]`,
	} {
		if _, _, err := DecodeAnthropicText([]byte(`{"messages":[`+user+`],`+fields+`}`), "m"); err != turn.ErrInvalid {
			t.Errorf("accepted %s", fields)
		}
	}
	for _, messages := range []string{
		"", `{"role":"assistant","content":"prefill"}`, `{"role":"system","content":"hi"},` + user,
		`{"role":"user","content":[{"type":"text","text":"caption"},{"type":"image"}]}`,
		`{"role":"assistant","content":[{"type":"thinking","thinking":"hidden"}]},` + user,
		`{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"read","input":{}}]},
		  {"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"ok"}]}`,
	} {
		if _, _, err := DecodeAnthropicText([]byte(`{"messages":[`+messages+`]}`), "m"); err != turn.ErrInvalid {
			t.Errorf("accepted %s", messages)
		}
	}
}

func TestGeminiTextRejectsLossyFields(t *testing.T) {
	const user = `"contents":[{"parts":[{"text":"hello"}]}],`
	for _, fields := range []string{
		user + `"tools":[{"functionDeclarations":[{"name":"read"}]}]`,
		user + `"tool_config":{"function_calling_config":{"mode":"AUTO"}}`,
		user + `"systemInstruction":{"parts":[{"inlineData":{}}]}`,
		user + `"safetySettings":[{}]`, user + `"generationConfig":{"thinkingConfig":{}}`,
		user + `"generationConfig":{"responseModalities":["IMAGE"]}`, user + `"generation_config":{"candidate_count":2}`,
		user + `"generationConfig":{"maxOutputTokens":0}`, user + `"generationConfig":{"temperature":0}`,
		`"contents":[]`, `"contents":[{"parts":[] }]`, `"contents":[{"role":"model","parts":[{"text":"prefill"}]}]`,
		`"contents":[{"parts":[{"inlineData":{},"text":"caption"}]}]`,
		`"contents":[{"role":"model","parts":[{"thought":true,"text":"hidden"}]},{"parts":[{"text":"hi"}]}]`,
		`"contents":[{"role":"model","parts":[{"functionCall":{"name":"read"}}]},
		  {"parts":[{"functionResponse":{"name":"read","response":{}}}]}]`,
	} {
		if _, err := DecodeGeminiText([]byte("{"+fields+"}"), "m"); err != turn.ErrInvalid {
			t.Errorf("accepted %s", fields)
		}
	}
}
