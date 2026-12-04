package openai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sashabaranov/go-openai"
	"github.com/sashabaranov/go-openai/internal/test"
	"github.com/sashabaranov/go-openai/internal/test/checks"
)

// TestAudio Tests the transcription and translation endpoints of the API using the mocked server.
func TestAudio(t *testing.T) {
	client, server, teardown := setupOpenAITestServer()
	defer teardown()
	server.RegisterHandler("/v1/audio/transcriptions", handleAudioEndpoint)
	server.RegisterHandler("/v1/audio/translations", handleAudioEndpoint)

	testcases := []struct {
		name     string
		createFn func(context.Context, openai.AudioRequest) (openai.AudioResponse, error)
	}{
		{
			"transcribe",
			client.CreateTranscription,
		},
		{
			"translate",
			client.CreateTranslation,
		},
	}

	ctx := context.Background()

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fake.mp3")
			test.CreateTestFile(t, path)

			req := openai.AudioRequest{
				FilePath: path,
				Model:    "whisper-3",
			}
			_, err := tc.createFn(ctx, req)
			checks.NoError(t, err, "audio API error")
		})

		t.Run(tc.name+" (with reader)", func(t *testing.T) {
			req := openai.AudioRequest{
				FilePath: "fake.webm",
				Reader:   bytes.NewBuffer([]byte(`some webm binary data`)),
				Model:    "whisper-3",
			}
			_, err := tc.createFn(ctx, req)
			checks.NoError(t, err, "audio API error")
		})
	}
}

func TestAudioWithOptionalArgs(t *testing.T) {
	client, server, teardown := setupOpenAITestServer()
	defer teardown()
	server.RegisterHandler("/v1/audio/transcriptions", handleAudioEndpoint)
	server.RegisterHandler("/v1/audio/translations", handleAudioEndpoint)

	testcases := []struct {
		name     string
		createFn func(context.Context, openai.AudioRequest) (openai.AudioResponse, error)
	}{
		{
			"transcribe",
			client.CreateTranscription,
		},
		{
			"translate",
			client.CreateTranslation,
		},
	}

	ctx := context.Background()

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fake.mp3")
			test.CreateTestFile(t, path)

			req := openai.AudioRequest{
				FilePath:    path,
				Model:       "whisper-3",
				Prompt:      "用简体中文",
				Temperature: 0.5,
				Language:    "zh",
				Format:      openai.AudioResponseFormatSRT,
				TimestampGranularities: []openai.TranscriptionTimestampGranularity{
					openai.TranscriptionTimestampGranularitySegment,
					openai.TranscriptionTimestampGranularityWord,
				},
			}
			_, err := tc.createFn(ctx, req)
			checks.NoError(t, err, "audio API error")
		})
	}
}

// handleAudioEndpoint Handles the completion endpoint by the test server.
func handleAudioEndpoint(w http.ResponseWriter, r *http.Request) {
	var err error

	// audio endpoints only accept POST requests
	if r.Method != "POST" {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}

	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		http.Error(w, "failed to parse media type", http.StatusBadRequest)
		return
	}

	if !strings.HasPrefix(mediaType, "multipart") {
		http.Error(w, "request is not multipart", http.StatusBadRequest)
	}

	boundary, ok := params["boundary"]
	if !ok {
		http.Error(w, "no boundary in params", http.StatusBadRequest)
		return
	}

	fileData := &bytes.Buffer{}
	mr := multipart.NewReader(r.Body, boundary)
	part, err := mr.NextPart()
	if err != nil && errors.Is(err, io.EOF) {
		http.Error(w, "error accessing file", http.StatusBadRequest)
		return
	}
	if _, err = io.Copy(fileData, part); err != nil {
		http.Error(w, "failed to copy file", http.StatusInternalServerError)
		return
	}

	if len(fileData.Bytes()) == 0 {
		w.WriteHeader(http.StatusInternalServerError)
		http.Error(w, "received empty file data", http.StatusBadRequest)
		return
	}

	if _, err = w.Write([]byte(`{"body": "hello"}`)); err != nil {
		http.Error(w, "failed to write body", http.StatusInternalServerError)
		return
	}
}

func readMultipartFields(t *testing.T, r *http.Request) map[string][]string {
	t.Helper()
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	checks.NoErrorF(t, err, "failed to parse media type")

	fields := make(map[string][]string)
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, partErr := mr.NextPart()
		if errors.Is(partErr, io.EOF) {
			return fields
		}
		checks.NoErrorF(t, partErr, "failed to read multipart part")

		val, readErr := io.ReadAll(part)
		checks.NoErrorF(t, readErr, "failed to read multipart part body")
		fields[part.FormName()] = append(fields[part.FormName()], string(val))
	}
}

func TestAudioTranscriptionWithLogprobs(t *testing.T) {
	client, server, teardown := setupOpenAITestServer()
	defer teardown()

	var gotFields map[string][]string
	server.RegisterHandler("/v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		gotFields = readMultipartFields(t, r)
		w.Header().Set("Content-Type", "application/json")
		_, writeErr := w.Write([]byte(`{
			"text": "Hello world",
			"logprobs": [
				{"token": "Hello", "logprob": -0.00123, "bytes": [72, 101, 108, 108, 111]},
				{"token": " world", "logprob": -0.00456, "bytes": [32, 119, 111, 114, 108, 100]}
			]
		}`))
		checks.NoError(t, writeErr, "failed to write response")
	})

	path := filepath.Join(t.TempDir(), "fake.mp3")
	test.CreateTestFile(t, path)

	resp, err := client.CreateTranscription(context.Background(), openai.AudioRequest{
		FilePath: path,
		Model:    openai.GPT4oTranscribe,
		Format:   openai.AudioResponseFormatJSON,
		Include: []openai.TranscriptionInclude{
			openai.TranscriptionIncludeLogprobs,
		},
	})
	checks.NoErrorF(t, err, "CreateTranscription error")

	wantInclude := []string{"logprobs"}
	if !reflect.DeepEqual(gotFields["include[]"], wantInclude) {
		t.Fatalf("include[] = %v, want %v", gotFields["include[]"], wantInclude)
	}

	if resp.Text != "Hello world" {
		t.Fatalf("resp.Text = %q, want %q", resp.Text, "Hello world")
	}

	wantLogprobs := []openai.TranscriptionLogprob{
		{Token: "Hello", Logprob: -0.00123, Bytes: []int{72, 101, 108, 108, 111}},
		{Token: " world", Logprob: -0.00456, Bytes: []int{32, 119, 111, 114, 108, 100}},
	}
	if !reflect.DeepEqual(resp.Logprobs, wantLogprobs) {
		t.Fatalf("resp.Logprobs = %+v, want %+v", resp.Logprobs, wantLogprobs)
	}

	rawEmpty, marshalErr := json.Marshal(openai.AudioResponse{Text: "plain"})
	checks.NoErrorF(t, marshalErr, "marshal AudioResponse without logprobs")
	if strings.Contains(string(rawEmpty), "logprobs") {
		t.Fatalf("expected logprobs to be omitted when empty, got %s", string(rawEmpty))
	}
}
