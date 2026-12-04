package voiceclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client — HTTP-клиент к Python voice sidecar.
type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: 15 * time.Second},
	}
}

type Health struct {
	Status string `json:"status"`
	STT    string `json:"stt"`
	TTS    string `json:"tts"`
	VAD    string `json:"vad"`
}

type Transcript struct {
	Text       string  `json:"text"`
	Engine     string  `json:"engine"`
	LatencyMs  int     `json:"latencyMs"`
	AudioMs    int     `json:"audioMs"`
	SpeechMs   int     `json:"speechMs"`
	Confidence float64 `json:"confidence"`
}

type Speech struct {
	WAV        []byte
	Engine     string
	SampleRate int
	Channels   int
	Duration   time.Duration
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var result Health
	if err := c.getJSON(ctx, "/healthz", &result); err != nil {
		return result, err
	}
	return result, nil
}

func (c *Client) Transcribe(ctx context.Context, audio []byte, sampleRate int, vad bool) (Transcript, error) {
	if sampleRate <= 0 {
		sampleRate = 16000
	}

	endpoint := fmt.Sprintf("%s/stt?sample_rate=%d&vad=%t", c.baseURL, sampleRate, vad)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(audio))
	if err != nil {
		return Transcript{}, err
	}
	request.Header.Set("Content-Type", "audio/wav")

	response, err := c.http.Do(request)
	if err != nil {
		return Transcript{}, fmt.Errorf("voice stt: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode/100 != 2 {
		return Transcript{}, responseError("voice stt", response)
	}

	var result Transcript
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return Transcript{}, fmt.Errorf("voice stt decode: %w", err)
	}
	return result, nil
}

func (c *Client) Synthesize(ctx context.Context, text string) (Speech, error) {
	payload, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return Speech{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, c.baseURL+"/tts", bytes.NewReader(payload),
	)
	if err != nil {
		return Speech{}, err
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := c.http.Do(request)
	if err != nil {
		return Speech{}, fmt.Errorf("voice tts: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode/100 != 2 {
		return Speech{}, responseError("voice tts", response)
	}

	wav, err := io.ReadAll(response.Body)
	if err != nil {
		return Speech{}, fmt.Errorf("voice tts read: %w", err)
	}

	sampleRate, channels, duration := wavInfo(wav)
	return Speech{
		WAV:        wav,
		Engine:     response.Header.Get("X-Engine"),
		SampleRate: sampleRate,
		Channels:   channels,
		Duration:   duration,
	}, nil
}

func (c *Client) getJSON(ctx context.Context, path string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("voice: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode/100 != 2 {
		return responseError("voice", response)
	}
	return json.NewDecoder(response.Body).Decode(target)
}

func responseError(prefix string, response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.Error != "" {
		return fmt.Errorf("%s: %s", prefix, payload.Error)
	}
	return fmt.Errorf("%s: status %d", prefix, response.StatusCode)
}

// wavInfo читает RIFF/WAVE, чтобы понять длительность фразы.
func wavInfo(data []byte) (sampleRate, channels int, duration time.Duration) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, 0, 0
	}

	var dataSize int
	bits := 16
	offset := 12
	for offset+8 <= len(data) {
		id := string(data[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		start := offset + 8
		end := start + size
		if end > len(data) {
			end = len(data)
		}

		switch id {
		case "fmt ":
			if size >= 16 {
				channels = int(binary.LittleEndian.Uint16(data[start+2 : start+4]))
				sampleRate = int(binary.LittleEndian.Uint32(data[start+4 : start+8]))
				bits = int(binary.LittleEndian.Uint16(data[start+14 : start+16]))
			}
		case "data":
			dataSize = size
		}

		offset = end
		if size%2 == 1 {
			offset++
		}
	}

	if sampleRate <= 0 || channels <= 0 || bits <= 0 || dataSize <= 0 {
		return sampleRate, channels, 0
	}

	bytesPerSecond := sampleRate * channels * bits / 8
	if bytesPerSecond <= 0 {
		return sampleRate, channels, 0
	}
	return sampleRate, channels, time.Duration(float64(dataSize) / float64(bytesPerSecond) * float64(time.Second))
}
