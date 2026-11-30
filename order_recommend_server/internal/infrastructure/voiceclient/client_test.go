package voiceclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"personal-ai-assistant/internal/domain"
)

func TestClientSynthesizeAndTranscribe(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Health{Status: "ok", STT: "vosk", TTS: "piper"})
	})
	mux.HandleFunc("POST /tts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("X-Engine", "piper")
		_, _ = w.Write(testWAV(200 * time.Millisecond))
	})
	mux.HandleFunc("POST /stt", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("sample_rate"); got != "16000" {
			t.Errorf("sample_rate: %q", got)
		}
		if got := r.URL.Query().Get("vad"); got != "true" {
			t.Errorf("vad: %q", got)
		}
		_ = json.NewEncoder(w).Encode(Transcript{Text: "бери", Engine: "vosk", LatencyMs: 10})
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	client := New(server.URL)

	health, err := client.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if health.STT != "vosk" || health.TTS != "piper" {
		t.Fatalf("health: %+v", health)
	}

	speech, err := client.Synthesize(context.Background(), "бери")
	if err != nil {
		t.Fatal(err)
	}
	if speech.Engine != "piper" || speech.SampleRate != 16000 {
		t.Fatalf("speech: %+v", speech)
	}
	if speech.Duration < 150*time.Millisecond || speech.Duration > 250*time.Millisecond {
		t.Fatalf("duration: %v", speech.Duration)
	}

	transcript, err := client.Transcribe(context.Background(), speech.WAV, 16000, true)
	if err != nil {
		t.Fatal(err)
	}
	if transcript.Text != "бери" {
		t.Fatalf("transcript: %+v", transcript)
	}
}

func TestTTSSpeakerCallsOnStart(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /tts", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(testWAV(150 * time.Millisecond))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	speaker := NewTTSSpeaker(New(server.URL))
	started := make(chan time.Time, 1)

	begin := time.Now()
	err := speaker.Speak(context.Background(), domain.Phrase{Text: "бери"}, func(at time.Time) {
		started <- at
	})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(begin); elapsed < 100*time.Millisecond {
		t.Fatalf("speaker did not wait for duration: %v", elapsed)
	}

	select {
	case at := <-started:
		if at.Before(begin) {
			t.Fatalf("started before call: %v", at)
		}
	default:
		t.Fatal("onStart was not called")
	}
}

func testWAV(duration time.Duration) []byte {
	const sampleRate = 16000
	frames := int(sampleRate * duration.Seconds())
	data := make([]byte, frames*2)
	for i := 0; i < frames; i++ {
		binary.LittleEndian.PutUint16(data[i*2:], uint16(1000*((i/10)%2)))
	}

	buffer := &bytes.Buffer{}
	buffer.WriteString("RIFF")
	_ = binary.Write(buffer, binary.LittleEndian, uint32(36+len(data)))
	buffer.WriteString("WAVE")
	buffer.WriteString("fmt ")
	_ = binary.Write(buffer, binary.LittleEndian, uint32(16))
	_ = binary.Write(buffer, binary.LittleEndian, uint16(1))
	_ = binary.Write(buffer, binary.LittleEndian, uint16(1))
	_ = binary.Write(buffer, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buffer, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(buffer, binary.LittleEndian, uint16(2))
	_ = binary.Write(buffer, binary.LittleEndian, uint16(16))
	buffer.WriteString("data")
	_ = binary.Write(buffer, binary.LittleEndian, uint32(len(data)))
	buffer.Write(data)
	return buffer.Bytes()
}
