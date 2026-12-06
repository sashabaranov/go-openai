package openai_test

import (
	"encoding/json"
	"testing"

	"github.com/sashabaranov/go-openai"
)

func TestChatCompletionMessageAudioReference(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name: "audio response",
			input: `{"role":"assistant","content":null,` +
				`"audio":{"id":"audio_abc","data":"dGVzdA==","transcript":"Hello","expires_at":1760000000}}`,
			want: `{"role":"assistant","audio":{"id":"audio_abc"}}`,
		},
		{
			name:  "multipart message",
			input: `{"role":"assistant","content":[{"type":"text","text":"Hello"}],"audio":{"id":"audio_abc"}}`,
			want:  `{"role":"assistant","content":[{"type":"text","text":"Hello"}],"audio":{"id":"audio_abc"}}`,
		},
		{
			name:  "text only",
			input: `{"role":"assistant","content":"Hello","audio":null}`,
			want:  `{"role":"assistant","content":"Hello"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var msg openai.ChatCompletionMessage
			if err := json.Unmarshal([]byte(tt.input), &msg); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(msg)
			if err != nil {
				t.Fatal(err)
			}
			if got := string(data); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestChatCompletionRequestAssistantAudio(t *testing.T) {
	req := openai.ChatCompletionRequest{
		Messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleAssistant, Audio: &openai.ChatMessageAudio{ID: "audio_abc"}},
			{Role: openai.ChatMessageRoleUser, Content: "Could you repeat that?"},
		},
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []json.RawMessage
	}
	if decodeErr := json.Unmarshal(data, &body); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if len(body.Messages) != 2 {
		t.Fatalf("got %d messages, want 2", len(body.Messages))
	}
	const want = `{"role":"assistant","audio":{"id":"audio_abc"}}`
	if got := string(body.Messages[0]); got != want {
		t.Errorf("assistant message = %s, want %s", got, want)
	}
}
