package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"

	utils "github.com/sashabaranov/go-openai/internal"
)

// Audio transcription models provided by OpenAI.
const (
	Whisper1               = "whisper-1"
	GPT4oTranscribe        = "gpt-4o-transcribe"
	GPT4oMiniTranscribe    = "gpt-4o-mini-transcribe"
	GPT4oTranscribeDiarize = "gpt-4o-transcribe-diarize"
	GPTTranscribe          = "gpt-transcribe"
)

// Response formats; Whisper uses AudioResponseFormatJSON by default.
type AudioResponseFormat string

const (
	AudioResponseFormatJSON        AudioResponseFormat = "json"
	AudioResponseFormatText        AudioResponseFormat = "text"
	AudioResponseFormatSRT         AudioResponseFormat = "srt"
	AudioResponseFormatVerboseJSON AudioResponseFormat = "verbose_json"
	AudioResponseFormatVTT         AudioResponseFormat = "vtt"
)

type TranscriptionTimestampGranularity string

const (
	TranscriptionTimestampGranularityWord    TranscriptionTimestampGranularity = "word"
	TranscriptionTimestampGranularitySegment TranscriptionTimestampGranularity = "segment"
)

// TranscriptionInclude is additional information to include in a transcription response.
type TranscriptionInclude string

const (
	// TranscriptionIncludeLogprobs returns the log probabilities of the tokens in the transcription.
	// It only works with AudioResponseFormatJSON and supported gpt-4o-transcribe models.
	TranscriptionIncludeLogprobs TranscriptionInclude = "logprobs"
)

// TranscriptionChunkingStrategy configures server-side VAD chunking for transcription.
// Assign it to AudioRequest.ChunkingStrategy when you need explicit control; pass the
// string "auto" instead to let the server pick the boundaries.
type TranscriptionChunkingStrategy struct {
	Type              string  `json:"type"` // "server_vad"
	PrefixPaddingMs   int     `json:"prefix_padding_ms,omitempty"`
	SilenceDurationMs int     `json:"silence_duration_ms,omitempty"`
	Threshold         float64 `json:"threshold,omitempty"`
}

// AudioRequest represents a request structure for audio API.
type AudioRequest struct {
	Model string

	// FilePath is either an existing file in your filesystem or a filename representing the contents of Reader.
	FilePath string

	// Reader is an optional io.Reader when you do not want to use an existing file.
	Reader io.Reader

	Prompt                 string
	Temperature            float32
	Language               string // Only for transcription.
	Format                 AudioResponseFormat
	TimestampGranularities []TranscriptionTimestampGranularity // Only for transcription.

	// ChunkingStrategy controls how the audio is split before processing. Diarization models
	// such as gpt-4o-transcribe-diarize require it on longer audio, otherwise the API rejects
	// the request. Pass the string "auto" or a TranscriptionChunkingStrategy. Only for transcription.
	ChunkingStrategy any

	// Include requests additional information in the response, e.g. TranscriptionIncludeLogprobs.
	// Only for transcription.
	Include []TranscriptionInclude
}

// AudioResponse represents a response structure for audio API.
type AudioResponse struct {
	Task     string  `json:"task"`
	Language string  `json:"language"`
	Duration float64 `json:"duration"`
	Segments []struct {
		ID               int     `json:"id"`
		Seek             int     `json:"seek"`
		Start            float64 `json:"start"`
		End              float64 `json:"end"`
		Text             string  `json:"text"`
		Tokens           []int   `json:"tokens"`
		Temperature      float64 `json:"temperature"`
		AvgLogprob       float64 `json:"avg_logprob"`
		CompressionRatio float64 `json:"compression_ratio"`
		NoSpeechProb     float64 `json:"no_speech_prob"`
		Transient        bool    `json:"transient"`
	} `json:"segments"`
	Words []struct {
		Word  string  `json:"word"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"words"`
	Text string `json:"text"`
	// Logprobs contains token log probabilities when TranscriptionIncludeLogprobs is requested.
	Logprobs []TranscriptionLogprob `json:"logprobs,omitempty"`

	httpHeader
}

// TranscriptionLogprob is the log probability of a token in the transcription.
type TranscriptionLogprob struct {
	Token   string  `json:"token"`
	Logprob float64 `json:"logprob"`
	Bytes   []int   `json:"bytes"`
}

type audioTextResponse struct {
	Text string `json:"text"`

	httpHeader
}

func (r *audioTextResponse) ToAudioResponse() AudioResponse {
	return AudioResponse{
		Text:       r.Text,
		httpHeader: r.httpHeader,
	}
}

// CreateTranscription — API call to create a transcription. Returns transcribed text.
func (c *Client) CreateTranscription(
	ctx context.Context,
	request AudioRequest,
) (response AudioResponse, err error) {
	return c.callAudioAPI(ctx, request, "transcriptions")
}

// CreateTranslation — API call to translate audio into English.
func (c *Client) CreateTranslation(
	ctx context.Context,
	request AudioRequest,
) (response AudioResponse, err error) {
	return c.callAudioAPI(ctx, request, "translations")
}

// callAudioAPI — API call to an audio endpoint.
func (c *Client) callAudioAPI(
	ctx context.Context,
	request AudioRequest,
	endpointSuffix string,
) (response AudioResponse, err error) {
	var formBody bytes.Buffer
	builder := c.createFormBuilder(&formBody)

	if err = audioMultipartForm(request, builder); err != nil {
		return AudioResponse{}, err
	}

	urlSuffix := fmt.Sprintf("/audio/%s", endpointSuffix)
	req, err := c.newRequest(
		ctx,
		http.MethodPost,
		c.fullURL(urlSuffix, withModel(request.Model)),
		withBody(&formBody),
		withContentType(builder.FormDataContentType()),
	)
	if err != nil {
		return AudioResponse{}, err
	}

	if request.HasJSONResponse() {
		err = c.sendRequest(req, &response)
	} else {
		var textResponse audioTextResponse
		err = c.sendRequest(req, &textResponse)
		response = textResponse.ToAudioResponse()
	}
	if err != nil {
		return AudioResponse{}, err
	}
	return
}

// HasJSONResponse returns true if the response format is JSON.
func (r AudioRequest) HasJSONResponse() bool {
	return r.Format == "" || r.Format == AudioResponseFormatJSON || r.Format == AudioResponseFormatVerboseJSON
}

// audioMultipartForm creates a form with audio file contents and the name of the model to use for
// audio processing.
func audioMultipartForm(request AudioRequest, b utils.FormBuilder) error {
	err := createFileField(request, b)
	if err != nil {
		return err
	}

	err = b.WriteField("model", request.Model)
	if err != nil {
		return fmt.Errorf("writing model name: %w", err)
	}

	// Create a form field for the prompt (if provided)
	if request.Prompt != "" {
		err = b.WriteField("prompt", request.Prompt)
		if err != nil {
			return fmt.Errorf("writing prompt: %w", err)
		}
	}

	// Create a form field for the format (if provided)
	if request.Format != "" {
		err = b.WriteField("response_format", string(request.Format))
		if err != nil {
			return fmt.Errorf("writing format: %w", err)
		}
	}

	// Create a form field for the temperature (if provided)
	if request.Temperature != 0 {
		err = b.WriteField("temperature", fmt.Sprintf("%.2f", request.Temperature))
		if err != nil {
			return fmt.Errorf("writing temperature: %w", err)
		}
	}

	// Create a form field for the language (if provided)
	if request.Language != "" {
		err = b.WriteField("language", request.Language)
		if err != nil {
			return fmt.Errorf("writing language: %w", err)
		}
	}

	// Create form fields for the timestamp granularities (if provided)
	if err = writeTimestampGranularities(request.TimestampGranularities, b); err != nil {
		return err
	}

	// Create a form field for the chunking strategy (if provided)
	if err = writeChunkingStrategy(request.ChunkingStrategy, b); err != nil {
		return err
	}

	// Create form fields for the include options (if provided)
	if err = writeInclude(request.Include, b); err != nil {
		return err
	}

	// Close the multipart writer
	return b.Close()
}

func writeTimestampGranularities(granularities []TranscriptionTimestampGranularity, b utils.FormBuilder) error {
	for _, tg := range granularities {
		if err := b.WriteField("timestamp_granularities[]", string(tg)); err != nil {
			return fmt.Errorf("writing timestamp_granularities[]: %w", err)
		}
	}
	return nil
}

func writeInclude(include []TranscriptionInclude, b utils.FormBuilder) error {
	for _, inc := range include {
		if err := b.WriteField("include[]", string(inc)); err != nil {
			return fmt.Errorf("writing include[]: %w", err)
		}
	}
	return nil
}

// writeChunkingStrategy serializes ChunkingStrategy into the multipart form. A plain string
// such as "auto" is sent verbatim; anything else is JSON-encoded (e.g. server_vad config).
func writeChunkingStrategy(strategy any, b utils.FormBuilder) error {
	if strategy == nil {
		return nil
	}

	value, ok := strategy.(string)
	if !ok {
		data, err := json.Marshal(strategy)
		if err != nil {
			return fmt.Errorf("marshaling chunking_strategy: %w", err)
		}
		value = string(data)
	}

	if err := b.WriteField("chunking_strategy", value); err != nil {
		return fmt.Errorf("writing chunking_strategy: %w", err)
	}
	return nil
}

// createFileField creates the "file" form field from either an existing file or by using the reader.
func createFileField(request AudioRequest, b utils.FormBuilder) error {
	if request.Reader != nil {
		err := b.CreateFormFileReader("file", request.Reader, request.FilePath)
		if err != nil {
			return fmt.Errorf("creating form using reader: %w", err)
		}
		return nil
	}

	f, err := os.Open(request.FilePath)
	if err != nil {
		return fmt.Errorf("opening audio file: %w", err)
	}
	defer f.Close()

	err = b.CreateFormFile("file", f)
	if err != nil {
		return fmt.Errorf("creating form file: %w", err)
	}

	return nil
}
