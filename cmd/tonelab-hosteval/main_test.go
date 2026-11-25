package main

import "testing"

func TestParseCodexEvents(t *testing.T) {
	data := []byte(`{"type":"thread.started","thread_id":"thread-1"}
{"type":"item.completed","item":{"type":"agent_message","text":"I will check."}}
{"type":"item.completed","item":{"type":"agent_message","text":"Which track?"}}`)
	got, err := parseEvents(data)
	if err != nil || got.thread != "thread-1" || got.answer != "Which track?" {
		t.Fatalf("events: %+v, %v", got, err)
	}
	if _, err = parseEvents([]byte(`{"type":"turn.failed","error":{"message":"rate limit"}}`)); err == nil {
		t.Fatal("expected an infrastructure error")
	}
}
