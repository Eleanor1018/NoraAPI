package responses

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Eleanor1018/NoraAPI/internal/turn"
)

type responseObject struct {
	ID                string         `json:"id"`
	Object            string         `json:"object"`
	CreatedAt         int64          `json:"created_at"`
	Status            string         `json:"status"`
	Error             *responseError `json:"error"`
	IncompleteDetails any            `json:"incomplete_details"`
	Model             string         `json:"model"`
	Output            []any          `json:"output"`
}

// Codex retries a generic failed stream even after a local tool ran.
// An incomplete terminal preserves that distinction and ends the turn.
func (r *responseObject) noOutput() {
	r.Status = "incomplete"
	r.IncompleteDetails = map[string]string{"reason": "no_output"}
}

type responseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type messageItem struct {
	ID      string           `json:"id"`
	Type    string           `json:"type"`
	Status  string           `json:"status"`
	Role    string           `json:"role"`
	Content []outputTextPart `json:"content"`
}

type outputTextPart struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Annotations []any  `json:"annotations"`
}

type functionCallItem struct {
	ID        string  `json:"id"`
	Type      string  `json:"type"`
	Status    string  `json:"status"`
	CallID    string  `json:"call_id"`
	Name      string  `json:"name"`
	Namespace string  `json:"namespace,omitempty"`
	Arguments *string `json:"arguments,omitempty"`
	Input     *string `json:"input,omitempty"`
}

type responseLifecycleEvent struct {
	Type           string         `json:"type"`
	SequenceNumber int            `json:"sequence_number"`
	Response       responseObject `json:"response"`
}

type outputItemEvent struct {
	Type           string `json:"type"`
	SequenceNumber int    `json:"sequence_number"`
	OutputIndex    int    `json:"output_index"`
	Item           any    `json:"item"`
}

type contentPartEvent struct {
	Type           string         `json:"type"`
	SequenceNumber int            `json:"sequence_number"`
	ItemID         string         `json:"item_id"`
	OutputIndex    int            `json:"output_index"`
	ContentIndex   int            `json:"content_index"`
	Part           outputTextPart `json:"part"`
}

type outputTextDeltaEvent struct {
	Type           string `json:"type"`
	SequenceNumber int    `json:"sequence_number"`
	ItemID         string `json:"item_id"`
	OutputIndex    int    `json:"output_index"`
	ContentIndex   int    `json:"content_index"`
	Delta          string `json:"delta"`
}

type outputTextDoneEvent struct {
	Type           string `json:"type"`
	SequenceNumber int    `json:"sequence_number"`
	ItemID         string `json:"item_id"`
	OutputIndex    int    `json:"output_index"`
	ContentIndex   int    `json:"content_index"`
	Text           string `json:"text"`
}

type functionCallArgsDeltaEvent struct {
	Type           string `json:"type"`
	SequenceNumber int    `json:"sequence_number"`
	ItemID         string `json:"item_id"`
	OutputIndex    int    `json:"output_index"`
	Delta          string `json:"delta"`
}

func completedMessageItem(id, text string) messageItem {
	return messageItem{
		ID:     id,
		Type:   "message",
		Status: "completed",
		Role:   "assistant",
		Content: []outputTextPart{
			{
				Type:        "output_text",
				Text:        text,
				Annotations: []any{},
			},
		},
	}
}

func completedFunctionCallItem(id string, call turn.Call) functionCallItem {
	item := functionCallItem{ID: id, Type: "function_call", Status: "completed", CallID: call.ID, Name: call.Name, Namespace: call.Namespace, Arguments: &call.Arguments}
	if call.Custom {
		item.Type = "custom_tool_call"
		item.Arguments = nil
		item.Input = &call.Arguments
	}
	return item
}

func (h *handler) serveSSE(w http.ResponseWriter, r *http.Request, session string, turnReq turn.Request) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	s := &sseStream{
		w:         w,
		rc:        http.NewResponseController(w),
		cancel:    cancel,
		respID:    newID("resp"),
		createdAt: h.now().Unix(),
		model:     turnReq.Model,
		output:    make([]any, 0, 2),
	}

	var emitErr error
	emit := func(ev turn.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.writeErr != nil {
			return s.writeErr
		}
		if emitErr != nil {
			return emitErr
		}
		if ev.KeepAlive {
			if err := s.ensureStarted(); err != nil {
				return err
			}
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				s.writeErr = err
				cancel()
				return err
			}
			if err := s.rc.Flush(); err != nil {
				s.writeErr = err
				cancel()
				return err
			}
			return nil
		}
		if ev.Delta == "" && ev.Call == nil {
			return nil
		}
		if ev.Call != nil && (ev.Call.ID == "" || ev.Call.Name == "") {
			emitErr = errMalformedCall
			return emitErr
		}
		if ev.Delta != "" {
			if err := s.emitDelta(ev.Delta); err != nil {
				return err
			}
		}
		if ev.Call != nil {
			if err := s.emitCall(*ev.Call); err != nil {
				return err
			}
		}
		return nil
	}

	err := h.execute(ctx, session, turnReq, emit)
	if s.writeErr != nil || errors.Is(r.Context().Err(), context.Canceled) {
		return
	}
	if err == nil {
		err = emitErr
	}
	if err == nil {
		if ctxErr := r.Context().Err(); ctxErr != nil {
			err = ctxErr
		}
	}
	noOutput := errors.Is(err, ErrNoOutput)
	if err != nil && !noOutput {
		he := classifyError(err)
		if !s.started {
			writeError(w, he)
			return
		}
		_ = s.fail(he)
		return
	}

	_ = s.finish(noOutput)
}

type sseStream struct {
	w               http.ResponseWriter
	rc              *http.ResponseController
	cancel          context.CancelFunc
	respID          string
	createdAt       int64
	model           string
	started         bool
	seq             int
	output          []any
	nextOutputIndex int
	openMsgID       string
	openMsgIndex    int
	openMsgText     strings.Builder
	writeErr        error
}

func (s *sseStream) baseResponse(status string, output []any, respErr *responseError) responseObject {
	if output == nil {
		output = []any{}
	}
	return responseObject{
		ID:        s.respID,
		Object:    "response",
		CreatedAt: s.createdAt,
		Status:    status,
		Error:     respErr,
		Model:     s.model,
		Output:    output,
	}
}

func (s *sseStream) ensureStarted() error {
	if s.started {
		return nil
	}
	s.w.Header().Set("Content-Type", "text/event-stream")
	s.w.Header().Set("Cache-Control", "no-cache")
	s.w.Header().Set("X-Accel-Buffering", "no")
	s.w.WriteHeader(http.StatusOK)
	s.started = true

	inProgress := s.baseResponse("in_progress", []any{}, nil)
	if err := s.send("response.created", responseLifecycleEvent{
		Type:           "response.created",
		SequenceNumber: s.seq,
		Response:       inProgress,
	}); err != nil {
		return err
	}
	return s.send("response.in_progress", responseLifecycleEvent{
		Type:           "response.in_progress",
		SequenceNumber: s.seq,
		Response:       inProgress,
	})
}

func (s *sseStream) openMessage() error {
	if s.openMsgID != "" {
		return nil
	}
	s.openMsgID = newID("msg")
	s.openMsgIndex = s.nextOutputIndex
	s.nextOutputIndex++
	s.openMsgText.Reset()

	if err := s.send("response.output_item.added", outputItemEvent{
		Type:           "response.output_item.added",
		SequenceNumber: s.seq,
		OutputIndex:    s.openMsgIndex,
		Item: messageItem{
			ID:      s.openMsgID,
			Type:    "message",
			Status:  "in_progress",
			Role:    "assistant",
			Content: []outputTextPart{},
		},
	}); err != nil {
		return err
	}

	return s.send("response.content_part.added", contentPartEvent{
		Type:           "response.content_part.added",
		SequenceNumber: s.seq,
		ItemID:         s.openMsgID,
		OutputIndex:    s.openMsgIndex,
		ContentIndex:   0,
		Part: outputTextPart{
			Type:        "output_text",
			Text:        "",
			Annotations: []any{},
		},
	})
}

func (s *sseStream) closeMessage() error {
	if s.openMsgID == "" {
		return nil
	}
	id := s.openMsgID
	idx := s.openMsgIndex
	text := s.openMsgText.String()
	s.openMsgID = ""
	s.openMsgText.Reset()

	if err := s.send("response.output_text.done", outputTextDoneEvent{
		Type:           "response.output_text.done",
		SequenceNumber: s.seq,
		ItemID:         id,
		OutputIndex:    idx,
		ContentIndex:   0,
		Text:           text,
	}); err != nil {
		return err
	}

	part := outputTextPart{
		Type:        "output_text",
		Text:        text,
		Annotations: []any{},
	}
	if err := s.send("response.content_part.done", contentPartEvent{
		Type:           "response.content_part.done",
		SequenceNumber: s.seq,
		ItemID:         id,
		OutputIndex:    idx,
		ContentIndex:   0,
		Part:           part,
	}); err != nil {
		return err
	}

	doneItem := completedMessageItem(id, text)
	if err := s.send("response.output_item.done", outputItemEvent{
		Type:           "response.output_item.done",
		SequenceNumber: s.seq,
		OutputIndex:    idx,
		Item:           doneItem,
	}); err != nil {
		return err
	}

	s.output = append(s.output, doneItem)
	return nil
}

func (s *sseStream) emitDelta(delta string) error {
	if err := s.ensureStarted(); err != nil {
		return err
	}
	if err := s.openMessage(); err != nil {
		return err
	}
	s.openMsgText.WriteString(delta)
	return s.send("response.output_text.delta", outputTextDeltaEvent{
		Type:           "response.output_text.delta",
		SequenceNumber: s.seq,
		ItemID:         s.openMsgID,
		OutputIndex:    s.openMsgIndex,
		ContentIndex:   0,
		Delta:          delta,
	})
}

func (s *sseStream) emitCall(call turn.Call) error {
	if err := s.ensureStarted(); err != nil {
		return err
	}
	if err := s.closeMessage(); err != nil {
		return err
	}

	idx := s.nextOutputIndex
	s.nextOutputIndex++
	itemID := newID("fc")

	first := call
	first.Arguments = ""
	pending := completedFunctionCallItem(itemID, first)
	pending.Status = "in_progress"
	if err := s.send("response.output_item.added", outputItemEvent{
		Type: "response.output_item.added", SequenceNumber: s.seq, OutputIndex: idx, Item: pending,
	}); err != nil {
		return err
	}
	kind, field := "response.function_call_arguments", "arguments"
	if call.Custom {
		kind, field = "response.custom_tool_call_input", "input"
	}
	if call.Arguments != "" {
		if err := s.send(kind+".delta", functionCallArgsDeltaEvent{
			Type: kind + ".delta", SequenceNumber: s.seq, ItemID: itemID, OutputIndex: idx, Delta: call.Arguments,
		}); err != nil {
			return err
		}
	}
	if err := s.send(kind+".done", map[string]any{
		"type": kind + ".done", "sequence_number": s.seq, "item_id": itemID,
		"output_index": idx, "name": call.Name, field: call.Arguments,
	}); err != nil {
		return err
	}

	doneItem := completedFunctionCallItem(itemID, call)
	if err := s.send("response.output_item.done", outputItemEvent{
		Type:           "response.output_item.done",
		SequenceNumber: s.seq,
		OutputIndex:    idx,
		Item:           doneItem,
	}); err != nil {
		return err
	}

	s.output = append(s.output, doneItem)
	return nil
}

func (s *sseStream) finish(noOutput bool) error {
	if err := s.ensureStarted(); err != nil {
		return err
	}
	if err := s.closeMessage(); err != nil {
		return err
	}
	resp := s.baseResponse("completed", s.output, nil)
	if noOutput {
		resp.noOutput()
	}
	kind := "response." + resp.Status
	return s.send(kind, responseLifecycleEvent{
		Type:           kind,
		SequenceNumber: s.seq,
		Response:       resp,
	})
}

func (s *sseStream) fail(he httpError) error {
	return s.send("response.failed", responseLifecycleEvent{
		Type:           "response.failed",
		SequenceNumber: s.seq,
		Response: s.baseResponse("failed", s.output, &responseError{
			Code:    he.code,
			Message: he.message,
		}),
	})
}

func (s *sseStream) send(eventType string, payload any) error {
	data, err := marshalJSON(payload)
	if err != nil {
		s.writeErr = err
		s.cancel()
		return err
	}

	var frame bytes.Buffer
	frame.Grow(len(eventType) + len(data) + 16)
	frame.WriteString("event: ")
	frame.WriteString(eventType)
	frame.WriteString("\ndata: ")
	frame.Write(data)
	frame.WriteString("\n\n")

	if _, err := s.w.Write(frame.Bytes()); err != nil {
		s.writeErr = err
		s.cancel()
		return err
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.writeErr = err
		s.cancel()
		return err
	}
	s.seq++
	return nil
}

func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func newID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}
