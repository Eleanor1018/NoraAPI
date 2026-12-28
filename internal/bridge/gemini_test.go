package bridge

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

func TestDecodeGeminiCLI(t *testing.T) {
	req, err := DecodeGemini([]byte(`{
		"systemInstruction":{"role":"user","parts":[{"text":"first"},{"text":"second"}]},
		"generationConfig":{"maxOutputTokens":65536,"thinkingConfig":{"includeThoughts":true,"thinkingBudget":-1}},
		"tools":[{"functionDeclarations":[
			{"name":"read","description":"Read file","parametersJsonSchema":{"type":"object","properties":{"file_name":{"type":"string"}},"required":["file_name"]}},
			{"name":"list"}
		]}],
		"contents":[
			{"parts":[{"text":"one"},{"text":" two\n"}]},
			{"role":"model","parts":[
				{"thought":true,"text":"private"},{"text":"answer","thoughtSignature":"opaque"},
				{"functionCall":{"id":"fc1","name":"read","args":{"file_name":"README.md","n":9007199254740993}},"thoughtSignature":"private"}
			]},
			{"role":"user","parts":[{"functionResponse":{"name":"read","id":"fc1","response":{"result":"雪雁","ok":true}}},{"text":"more"}]},
			{"role":"model","parts":[{"functionCall":{"name":"list"}}]},
			{"role":"function","parts":[{"functionResponse":{"name":"list","response":{"error":"denied"}}}]}
		]
	}`), "luna")
	if err != nil {
		t.Fatal(err)
	}
	if req.Model != "luna" || req.Instructions != "first\nsecond" || req.Effort != "" || len(req.Input) != 8 || len(req.Tools) != 2 {
		t.Fatalf("bad request %#v", req)
	}
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "opaque") ||
		!strings.Contains(string(req.Tools[0]), `"required":["file_name"]`) || !strings.Contains(string(req.Tools[1]), `"parameters":{"type":"object","properties":{}}`) {
		t.Fatalf("unexpected metadata or tools %s", raw)
	}
	type item struct {
		Role, Content, Name, Arguments, Output string
		CallID                                 string `json:"call_id"`
	}
	items := make([]item, len(req.Input))
	for i, raw := range req.Input {
		if err := json.Unmarshal(raw, &items[i]); err != nil {
			t.Fatal(err)
		}
	}
	if items[0].Role != "user" || items[0].Content != "one" || items[1].Content != " two\n" ||
		items[2].Role != "assistant" || items[2].Content != "answer" ||
		items[3].Name != "read" || items[3].CallID != "fc1" || items[3].Arguments != `{"file_name":"README.md","n":9007199254740993}` ||
		items[4].CallID != "fc1" || items[4].Output != `{"result":"雪雁","ok":true}` ||
		items[5].Content != "more" || items[6].Arguments != "{}" || items[6].CallID == "" ||
		items[6].CallID != items[7].CallID || items[7].Output != `{"error":"denied"}` {
		t.Fatalf("bad history %+v", items)
	}
}

func TestGeminiOpenAPISchema(t *testing.T) {
	req, err := DecodeGemini([]byte(`{
		"contents":[{"parts":[{"text":"hi"}]}],
		"tools":[{"functionDeclarations":[{"name":"read","parameters":{
			"type":"OBJECT","properties":{"type":{"type":"ARRAY","items":{"type":"STRING"}}},
			"default":{"type":"KEEP"},"required":["type"]
		}}]}],
		"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}},
		"toolConfig":{"functionCallingConfig":{"mode":"NONE"}}
	}`), "luna")
	if err != nil || req.ToolChoice != "none" || req.Effort != "high" || len(req.Tools) != 1 {
		t.Fatalf("bad request %+v, err %v", req, err)
	}
	schema := string(req.Tools[0])
	for _, want := range []string{`"type":"array"`, `"type":"object"`, `"type":"string"`, `"type":"KEEP"`, `"required":["type"]`} {
		if !strings.Contains(schema, want) {
			t.Errorf("missing %q in %s", want, schema)
		}
	}
}

func TestGeminiRejectsUnrepresentableInput(t *testing.T) {
	const user = `"contents":[{"parts":[{"text":"hi"}]}],`
	const call = `"contents":[{"role":"model","parts":[{"functionCall":{"id":"a","name":"read"}}]},`
	for _, fields := range []string{
		`"contents":[]`,
		`"contents":[{"role":"system","parts":[{"text":"override"}]}]`,
		`"contents":[{"parts":[{"inlineData":{"data":"AAAA"},"text":"caption"}]}]`,
		`"contents":[{"parts":[{"functionCall":{"name":"read"}}]}]`,
		`"contents":[{"parts":[{"functionResponse":{"name":"read","response":{}}}]}]`,
		`"contents":[{"role":"model","parts":[{"functionCall":{"name":"read"}}]}]`,
		call + `{"parts":[{"functionResponse":{"id":"b","name":"read","response":{}}}]}]`,
		call + `{"parts":[{"functionResponse":{"id":"a","name":"write","response":{}}}]}]`,
		call + `{"role":"model","parts":[{"functionCall":{"id":"b","name":"read"}}]},
			{"parts":[{"functionResponse":{"name":"read","response":{}}},{"functionResponse":{"name":"read","response":{}}}]}]`,
		user + `"tools":[{"googleSearch":{}}]`,
		user + `"tools":[{"functionDeclarations":[{"name":"x","parameters":{},"parametersJsonSchema":{}}]}]`,
		user + `"toolConfig":{"functionCallingConfig":{"mode":"ANY"}}`,
		user + `"generationConfig":{"candidateCount":2}`,
		user + `"generationConfig":{"seed":1.2}`,
		user + `"generationConfig":{"presencePenalty":-2.1}`,
		user + `"generationConfig":{"frequency_penalty":3}`,
		user + `"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_LOW_AND_ABOVE"}]`,
		user + `"generationConfig":{"temperature":-1}`,
		user + `"generationConfig":{"temperature":2.1}`,
		user + `"generationConfig":{"top_p":1.5}`,
		user + `"generationConfig":{"topK":-1}`,
		user + `"generationConfig":{"topK":"10"}`,
		user + `"generationConfig":{"topK":2,"top_k":3}`,
		user + `"generationConfig":{"responseMimeType":"application/json"}`,
		user + `"generationConfig":{"stopSequences":["stop"]}`,
		user + `"cachedContent":"secret"`,
	} {
		if _, err := DecodeGemini([]byte("{"+fields+"}"), "luna"); !errors.Is(err, turn.ErrInvalid) {
			t.Errorf("accepted %s", fields)
		}
	}
}

func TestGeminiMixedIDs(t *testing.T) {
	req, err := DecodeGemini([]byte(`{"contents":[
		{"role":"model","parts":[{"functionCall":{"name":"read"}},{"functionCall":{"name":"write","id":"gemini_call_1"}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"write","response":{}}},{"functionResponse":{"name":"read","response":{}}}]}
	]}`), "luna")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"gemini_call_2", "gemini_call_1", "gemini_call_1", "gemini_call_2"}
	for i, id := range want {
		if !strings.Contains(string(req.Input[i]), `"call_id":"`+id+`"`) {
			t.Fatalf("mismatched calls %s", req.Input)
		}
	}
	if _, err := DecodeGemini([]byte(`{"contents":[
		{"role":"model","parts":[{"functionCall":{"name":"read"}}]},
		{"role":"user","parts":[{"functionResponse":{"id":"gemini_call_1","name":"read","response":{}}}]}
	]}`), "luna"); !errors.Is(err, turn.ErrInvalid) {
		t.Fatalf("unknown response ID accepted")
	}
}

func TestGeminiProtoNames(t *testing.T) {
	req, err := DecodeGemini([]byte(`{
		"system_instruction":{"parts":[{"text":"system"}]},
		"generation_config":{"thinking_config":{"thinking_level":"LOW"}},
		"tools":[{"function_declarations":[{"name":"get","parameters_json_schema":{"type":"object","properties":{"user_ID":{"type":"integer"}}}}]}],
		"contents":[
			{"role":"model","parts":[{"thought_signature":"opaque","function_call":{"name":"get","args":{"user_ID":9007199254740993}}}]},
			{"role":"user","parts":[{"function_response":{"name":"get","response":{"Result_Key":true}}}]}
		]
	}`), "luna")
	if err != nil || req.Instructions != "system" || req.Effort != "low" || len(req.Input) != 2 || len(req.Tools) != 1 ||
		!strings.Contains(string(req.Tools[0]), "user_ID") || !strings.Contains(string(req.Input[0]), "user_ID") ||
		!strings.Contains(string(req.Input[0]), "9007199254740993") || !strings.Contains(string(req.Input[1]), "Result_Key") {
		t.Fatalf("bad legacy conversion %+v, err %v", req, err)
	}
}

func TestAntigravityResultRole(t *testing.T) {
	for _, id := range []string{"read1", "other", ""} {
		body := `{"contents":[{"role":"model","parts":[{"functionCall":{"id":"read1","name":"read_file","args":{}}}]},{"role":"model","parts":[{"functionResponse":{"id":"` + id + `","name":"read_file","response":{"output":"local"}}}]}]}`
		req, err := DecodeGemini([]byte(body), "luna")
		if (err == nil) != (id == "read1") || err == nil && !strings.Contains(string(req.Input[1]), "function_call_output") {
			t.Fatal("unexpected result association", id)
		}
	}
}

func TestGeminiSamplingHints(t *testing.T) {
	for _, cfg := range []string{
		`{"temperature":0,"topP":0.9,"topK":25,"seed":42}`,
		`{"top_p":1,"top_k":10}`,
		`{"presencePenalty":0,"frequencyPenalty":1}`,
		`{"presence_penalty":-1,"frequency_penalty":0}`,
	} {
		req, err := DecodeGemini([]byte(`{"contents":[{"parts":[{"text":"ok"}]}],"safetySettings":[],"generationConfig":`+cfg+`}`), "luna")
		if err != nil || len(req.Input) != 1 {
			t.Fatalf("sampling hints rejected %s", cfg)
		}
	}
}
