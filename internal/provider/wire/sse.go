package wire

import (
	"bufio"
	"bytes"
	"strings"
)

// maxSSELineLen bounds a single SSE line. OpenAI's Responses API embeds the
// full instructions object inside the response.created data line, which can
// exceed 100KB — far past bufio.Scanner's 64KB default token limit.
const maxSSELineLen = 32 * 1024 * 1024

// ParseSSE parses raw SSE data into events.
// SSE format: "event: <type>\ndata: <json>\n\n"
func ParseSSE(raw []byte) []SSEEvent {
	var events []SSEEvent
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), maxSSELineLen)

	var currentEvent string
	var dataLines []string

	for scanner.Scan() {
		line := scanner.Text()

		if line == "" {
			// Empty line = end of event
			if len(dataLines) > 0 {
				data := strings.Join(dataLines, "\n")
				events = append(events, SSEEvent{
					Event: currentEvent,
					Data:  []byte(data),
				})
			}
			currentEvent = ""
			dataLines = nil
			continue
		}

		// SSE comment line (e.g. ": keep-alive") — not part of any field.
		if strings.HasPrefix(line, ":") {
			continue
		}

		if strings.HasPrefix(line, "event: ") {
			currentEvent = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			dataLines = append(dataLines, strings.TrimPrefix(line, "data: "))
		} else if line == "data:" {
			dataLines = append(dataLines, "")
		}
	}

	// Handle trailing event without final newline
	if len(dataLines) > 0 {
		data := strings.Join(dataLines, "\n")
		events = append(events, SSEEvent{
			Event: currentEvent,
			Data:  []byte(data),
		})
	}

	return events
}

// LooksLikeSSE reports whether a response body starts with an SSE field line
// ("data:" or "event:"). JSON bodies start with '{' or '[', so sniffing the
// first non-whitespace bytes is unambiguous. Providers stream SSE under generic
// Content-Types (e.g. OpenAI /v1/responses as "application/json"), so header
// checks alone misroute these responses to the JSON parser.
func LooksLikeSSE(body []byte) bool {
	s := body
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\r' || s[0] == '\n') {
		s = s[1:]
	}
	return bytes.HasPrefix(s, []byte("data:")) || bytes.HasPrefix(s, []byte("event:"))
}
