package bridge

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

// Only wire fields that have a defined meaning on the CLI path are accepted.
// Opaque user data (in particular function arguments) stays as raw JSON.
type geminiRequest struct {
	SystemInstruction *geminiContent
	SafetySettings    []json.RawMessage
	Contents          []geminiContent
	Tools             []struct {
		FunctionDeclarations []struct {
			Name, Description                string
			Parameters, ParametersJsonSchema json.RawMessage
		}
	}
	ToolConfig struct {
		FunctionCallingConfig struct {
			Mode string
		}
	}
	GenerationConfig struct {
		CandidateCount                    *int
		Temperature, TopP                 *float64
		Seed                              *int32
		PresencePenalty, FrequencyPenalty *float64
		TopK                              *int
		MaxOutputTokens                   *int
		ResponseMimeType                  string
		ResponseModalities                []string
		ThinkingConfig                    struct {
			IncludeThoughts bool
			ThinkingLevel   string
			ThinkingBudget  *int
		}
	}
}

type geminiContent struct {
	Role  string
	Parts []geminiPart
}

type geminiPart struct {
	Text             *string
	Thought          bool
	ThoughtSignature string
	FunctionCall     *struct {
		ID, Name string
		Args     json.RawMessage
	}
	FunctionResponse *struct {
		ID, Name string
		Response json.RawMessage
	}
}

// DecodeGemini translates the native request body. The path supplies the model.
func DecodeGemini(body []byte, model string) (turn.Request, error) {
	var wire geminiRequest
	if !json.Valid(body) || !wire.decode(body) {
		return turn.Request{}, turn.ErrInvalid
	}
	req := turn.Request{Model: model}
	if !wire.configure(&req) {
		return turn.Request{}, turn.ErrInvalid
	}
	if sys := wire.SystemInstruction; sys != nil {
		if sys.Role != "" && sys.Role != "system" && sys.Role != "user" {
			return turn.Request{}, turn.ErrInvalid
		}
		var lines []string
		for _, p := range sys.Parts {
			if p.Text == nil || p.Thought || p.ThoughtSignature != "" || p.FunctionCall != nil || p.FunctionResponse != nil {
				return turn.Request{}, turn.ErrInvalid
			}
			lines = append(lines, *p.Text)
		}
		req.Instructions = strings.Join(lines, "\n")
	}
	for _, tool := range wire.Tools {
		if len(tool.FunctionDeclarations) == 0 {
			return turn.Request{}, turn.ErrInvalid
		}
		for _, fn := range tool.FunctionDeclarations {
			schema := fn.ParametersJsonSchema
			if len(fn.Parameters) != 0 {
				if len(schema) != 0 {
					return turn.Request{}, turn.ErrInvalid
				}
				var err error
				schema, err = geminiParameters(fn.Parameters)
				if err != nil {
					return turn.Request{}, turn.ErrInvalid
				}
			}
			if err := AddTool(&req, fn.Name, fn.Description, schema); err != nil {
				return turn.Request{}, err
			}
		}
	}
	h := geminiHistory{
		reserved: make(map[string]bool),
		pending:  make(map[string]map[string]bool),
	}
	for _, content := range wire.Contents {
		for _, p := range content.Parts {
			if c := p.FunctionCall; c != nil {
				h.reserved[c.ID] = true
			}
			if r := p.FunctionResponse; r != nil {
				h.reserved[r.ID] = true
			}
		}
	}
	for _, content := range wire.Contents {
		if len(content.Parts) == 0 {
			return turn.Request{}, turn.ErrInvalid
		}
		for _, p := range content.Parts {
			if err := p.appendTo(&h, content.Role); err != nil {
				return turn.Request{}, err
			}
		}
	}
	if !h.Complete() {
		return turn.Request{}, turn.ErrInvalid
	}
	req.Input = h.Items
	return req, nil
}

// ProtoJSON accepts the original snake_case field names as well as lower
// camel case. Decode modern SDK requests directly, including their raw JSON.
func (r *geminiRequest) decode(body []byte) bool {
	strict := func(data []byte) bool {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		return dec.Decode(r) == nil
	}
	if strict(body) {
		return true
	}
	if !bytes.Contains(body, []byte("_")) {
		return false
	}
	var tree map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if dec.Decode(&tree) != nil || !geminiFieldNames(tree, 0) {
		return false
	}
	data, err := json.Marshal(tree)
	*r = geminiRequest{}
	return err == nil && strict(data)
}

func geminiFieldNames(value any, depth int) bool {
	if depth > 8 {
		return false
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if !geminiFieldNames(item, depth+1) {
				return false
			}
		}
	case map[string]any:
		for key, child := range v {
			switch key {
			case "function_call", "function_response", "thought_signature", "system_instruction",
				"function_declarations", "parameters_json_schema", "tool_config", "function_calling_config",
				"safety_settings", "presence_penalty", "frequency_penalty",
				"generation_config", "candidate_count", "top_p", "top_k", "max_output_tokens", "response_mime_type",
				"response_modalities", "thinking_config", "thinking_level", "thinking_budget", "include_thoughts":
				words := strings.Split(key, "_")
				for i := 1; i < len(words); i++ {
					words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
				}
				name := strings.Join(words, "")
				if _, clash := v[name]; clash {
					return false
				}
				delete(v, key)
				v[name] = child
				key = name
			}
			// Never rewrite user schema, argument or result keys.
			switch key {
			case "contents", "parts", "systemInstruction", "tools", "functionDeclarations",
				"toolConfig", "functionCallingConfig", "generationConfig", "thinkingConfig":
				if !geminiFieldNames(child, depth+1) {
					return false
				}
			}
		}
	}
	return true
}

func (r *geminiRequest) configure(req *turn.Request) bool {
	switch mode := strings.ToLower(r.ToolConfig.FunctionCallingConfig.Mode); mode {
	case "", "mode_unspecified":
	case "auto", "none":
		req.ToolChoice = mode
	default:
		return false
	}
	c := r.GenerationConfig
	// Never silently drop a caller's safety requirements.
	if len(r.SafetySettings) != 0 {
		return false
	}
	for _, penalty := range []*float64{c.PresencePenalty, c.FrequencyPenalty} {
		if penalty != nil && (*penalty < -2 || *penalty > 2) {
			return false
		}
	}
	if c.CandidateCount != nil && *c.CandidateCount != 1 ||
		c.MaxOutputTokens != nil && *c.MaxOutputTokens <= 0 ||
		c.Temperature != nil && (*c.Temperature < 0 || *c.Temperature > 2) ||
		c.TopP != nil && (*c.TopP < 0 || *c.TopP > 1) ||
		c.TopK != nil && *c.TopK < 0 ||
		c.ResponseMimeType != "" && c.ResponseMimeType != "text/plain" ||
		len(c.ResponseModalities) > 0 && (len(c.ResponseModalities) != 1 || c.ResponseModalities[0] != "TEXT") {
		return false
	}
	// The CLI owns sampling and output limits. These hints and
	// includeThoughts are accepted but do not override its settings.
	t := c.ThinkingConfig
	if t.ThinkingBudget != nil {
		if t.ThinkingLevel != "" || *t.ThinkingBudget < -1 {
			return false
		}
		if *t.ThinkingBudget == 0 {
			req.Effort = "none"
		}
		return true
	}
	switch level := strings.ToLower(t.ThinkingLevel); level {
	case "", "thinking_level_unspecified":
	case "minimal", "low", "medium", "high":
		req.Effort = level
	default:
		return false
	}
	return true
}

// Legacy requests can mix calls with and without IDs. Reserve all explicit
// IDs, including results, so a synthesized ID cannot bind a stray result.
type geminiHistory struct {
	History
	reserved map[string]bool
	pending  map[string]map[string]bool
	nextID   int
}

func (h *geminiHistory) newID() string {
	for {
		h.nextID++
		id := "gemini_call_" + strconv.Itoa(h.nextID)
		if !h.reserved[id] {
			return id
		}
	}
}

func (p geminiPart) appendTo(h *geminiHistory, role string) error {
	if role == "" {
		role = "user"
	}
	if (p.Thought || p.ThoughtSignature != "") && role != "model" {
		return turn.ErrInvalid
	}
	switch {
	case p.FunctionCall != nil:
		if role != "model" || p.FunctionResponse != nil || p.Text != nil || p.Thought {
			return turn.ErrInvalid
		}
		call := p.FunctionCall
		if call.ID == "" {
			call.ID = h.newID()
		}
		if len(call.Args) == 0 {
			call.Args = json.RawMessage(`{}`)
		}
		if h.pending[call.Name] == nil {
			h.pending[call.Name] = make(map[string]bool)
		}
		h.pending[call.Name][call.ID] = true
		return h.Call(call.ID, call.Name, call.Args)
	case p.FunctionResponse != nil:
		result := p.FunctionResponse
		// agy labels a client result as model. Only accept that variant
		// when it identifies a pending call explicitly, never by name alone.
		validRole := role == "user" || role == "function" || role == "tool" || (role == "model" && result.ID != "")
		if !validRole || p.Text != nil || p.Thought || !object(result.Response) || result.Name == "" {
			return turn.ErrInvalid
		}
		// Earlier clients omit IDs. Match by name only if unambiguous.
		ids := h.pending[result.Name]
		if result.ID == "" {
			if len(ids) != 1 {
				return turn.ErrInvalid
			}
			for id := range ids {
				result.ID = id
			}
		}
		delete(ids, result.ID)
		return h.Result(result.ID, result.Name, string(result.Response))
	case role == "model" && (p.Thought || p.Text == nil && p.ThoughtSignature != ""):
		// Never inject Gemini reasoning or opaque signatures as visible text.
		return nil
	case p.Text != nil && (role == "user" || role == "model"):
		if role == "model" {
			role = "assistant"
		}
		return h.Text(role, *p.Text)
	default:
		return turn.ErrInvalid
	}
}
