// Package aitest helps tests fake the Claude Messages API.
package aitest

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Reply answers a Messages API request with resp, a response body (a
// message or an error) as the non-streaming API would return it. If the
// request asked to stream and resp is a message, it is sent as the
// server-sent events the streaming API would produce, with text split
// across two deltas.
func Reply(w http.ResponseWriter, requestBody []byte, status int, resp string) {
	var req struct {
		Stream bool `json:"stream"`
	}
	json.Unmarshal(requestBody, &req)
	var msg map[string]any
	if !req.Stream || status != http.StatusOK || json.Unmarshal([]byte(resp), &msg) != nil || msg["type"] != "message" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(resp))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(event string, data map[string]any) {
		data["type"] = event
		js, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, js)
	}
	usage, _ := msg["usage"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	start := map[string]any{}
	for k, v := range msg {
		start[k] = v
	}
	start["content"] = []any{}
	start["stop_reason"] = nil
	start["usage"] = map[string]any{"input_tokens": usage["input_tokens"], "output_tokens": 0}
	send("message_start", map[string]any{"message": start})
	for i, b := range blocks {
		block, _ := b.(map[string]any)
		empty := map[string]any{}
		for k, v := range block {
			empty[k] = v
		}
		switch block["type"] {
		case "text":
			empty["text"] = ""
			send("content_block_start", map[string]any{"index": i, "content_block": empty})
			text, _ := block["text"].(string)
			runes := []rune(text)
			half := len(runes) / 2
			for _, part := range []string{string(runes[:half]), string(runes[half:])} {
				send("content_block_delta", map[string]any{"index": i, "delta": map[string]any{"type": "text_delta", "text": part}})
			}
		case "tool_use":
			empty["input"] = map[string]any{}
			send("content_block_start", map[string]any{"index": i, "content_block": empty})
			input, _ := json.Marshal(block["input"])
			send("content_block_delta", map[string]any{"index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(input)}})
		default:
			send("content_block_start", map[string]any{"index": i, "content_block": block})
		}
		send("content_block_stop", map[string]any{"index": i})
	}
	send("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": msg["stop_reason"], "stop_sequence": nil},
		"usage": deltaUsage(usage),
	})
	send("message_stop", map[string]any{})
}

// deltaUsage is the usage a message_delta event carries: the output tokens,
// and server tool use when the message had any.
func deltaUsage(usage map[string]any) map[string]any {
	out := map[string]any{"output_tokens": usage["output_tokens"]}
	if st, ok := usage["server_tool_use"]; ok {
		out["server_tool_use"] = st
	}
	return out
}
