package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

func (o *Orchestrator) complete(ctx context.Context, conversation []message, tokens *Tokens) (message, *Error) {
	config := o.settings()
	ctx, span := startChatSpan(ctx, config.Model)
	started := time.Now()
	defer func() {
		span.SetAttributes(attribute.Int64("latency_ms", time.Since(started).Milliseconds()))
		span.End()
	}()

	body, err := json.Marshal(completionRequest{
		Model:       config.Model,
		Messages:    conversation,
		Tools:       o.apiTools(),
		Temperature: 0,
	})
	if err != nil {
		return message{}, &Error{Code: "internal", Message: "The request could not be encoded."}
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, config.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return message{}, &Error{Code: "llm_unreachable", Message: "The configured endpoint URL is not usable."}
	}
	request.Header.Set("Content-Type", "application/json")
	if config.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+config.APIKey)
	}

	response, err := o.http.Do(request)
	if err != nil {
		// A cancelled request is the user's decision, not a fault worth
		// naming as one.
		if cancelled(ctx) {
			return message{}, &Error{Code: "stopped", Message: "Stopped."}
		}
		// A local model can be slow enough to hit the deadline while being
		// perfectly reachable, and calling that "unreachable" sends the user
		// to check a URL that is fine.
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return message{}, &Error{
				Code:    "llm_timeout",
				Message: fmt.Sprintf("The model did not answer within %s. A local model may need a smaller context or a smaller model.", o.http.Timeout),
			}
		}
		// Otherwise the likeliest failure of all: the user configures this
		// URL, and a local runtime may simply not be running.
		return message{}, &Error{Code: "llm_unreachable", Message: "Could not reach the language model endpoint."}
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(response.Body)
	if err != nil {
		return message{}, &Error{Code: "llm_unreadable", Message: "The endpoint's reply could not be read."}
	}
	if response.StatusCode != http.StatusOK {
		return message{}, httpFailure(response.StatusCode, payload)
	}

	var decoded completionResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		// A proxy or a misconfigured URL answering with HTML looks like this.
		return message{}, &Error{Code: "llm_unreadable", Message: "The endpoint did not return a valid response."}
	}
	if len(decoded.Choices) == 0 {
		return message{}, &Error{Code: "llm_unreadable", Message: "The endpoint returned no reply."}
	}
	if decoded.Usage != nil {
		setChatUsageAttributes(span, decoded.Usage.Prompt, decoded.Usage.Completion, decoded.Usage.Details.Cached)
	}
	if tokens != nil {
		tokens.add(decoded)
	}
	return decoded.Choices[0].Message, nil
}

// httpFailure separates what the user can act on: a key to fix, a wait to
// take, or an endpoint that is simply down.
func httpFailure(status int, payload []byte) *Error {
	var decoded apiError
	var detail string
	if json.Unmarshal(payload, &decoded) == nil {
		detail = decoded.Error.Message
	}

	// Told apart from other rejections because the model can correct it,
	// which nothing else in this list can be.
	if status == http.StatusBadRequest && strings.Contains(detail, "did not match schema") {
		return &Error{Code: "llm_tool_call_invalid", Message: detail}
	}

	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &Error{Code: "llm_unauthorized", Message: withDetail("The endpoint rejected the API key.", detail)}
	case status == http.StatusTooManyRequests:
		return &Error{Code: "llm_rate_limited", Message: withDetail("The endpoint is rate limiting requests.", detail)}
	case status >= 500:
		return &Error{Code: "llm_unavailable", Message: withDetail("The endpoint reported an error.", detail)}
	default:
		return &Error{Code: "llm_rejected", Message: withDetail(fmt.Sprintf("The endpoint rejected the request (HTTP %d).", status), detail)}
	}
}

// correctionFor tells the model what to send rather than only what was wrong.
// The failure it addresses is a call serialized as text, where "true" and 0.5
// arrive quoted, so an example of the intended shape is more use than a
// restatement of the rule it already had.
func correctionFor(reason string) string {
	return "Your last tool call was rejected by the API: " + reason +
		" Send the call again as JSON with real types, not quoted text. " +
		`For example {"track_id": 2, "param_name": "mute", "value": true}, ` +
		`not {"track_id": "2", "param_name": "mute", "value": "true"}.`
}

// retryAfter reads the wait an endpoint suggests out of its own message.
// Taken from the text because the wait is stated there even when no
// Retry-After header is sent, and a suggested wait is more accurate than a
// number we would invent.
func retryAfter(detail string) (time.Duration, bool) {
	match := retryPattern.FindStringSubmatch(detail)
	if match == nil {
		return 0, false
	}
	amount, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	unit := time.Second
	if match[2] == "ms" {
		unit = time.Millisecond
	}

	pause := time.Duration(amount*float64(unit)) + 250*time.Millisecond
	if pause > maxWaitForRateLimit {
		return 0, false
	}
	return pause, true
}

var retryPattern = regexp.MustCompile(`try again in ([0-9.]+)\s*(ms|s)`)

func withDetail(message, detail string) string {
	if detail == "" {
		return message
	}
	return message + " " + detail
}
