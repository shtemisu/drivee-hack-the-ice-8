package usecase

import (
	"context"
	"sync"
	"testing"
	"time"

	"personal-ai-assistant/internal/domain"
)

type fakeClock struct{}

func (fakeClock) Now() time.Time { return time.Now() }

type recordingRecorder struct {
	mu      sync.Mutex
	records []Record
}

func (r *recordingRecorder) Record(_ context.Context, record Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, record)
	return nil
}

func (r *recordingRecorder) snapshot() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Record(nil), r.records...)
}

type fakeSpeaker struct {
	mu    sync.Mutex
	texts []string
}

func (s *fakeSpeaker) Speak(_ context.Context, phrase domain.Phrase, onStart func(time.Time)) error {
	onStart(time.Now())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.texts = append(s.texts, phrase.Text)
	return nil
}

func TestPolicySpeaksInOrder(t *testing.T) {
	speaker := &fakeSpeaker{}
	recorder := &recordingRecorder{}
	policy := NewPolicy(speaker, recorder, fakeClock{})
	policy.cooldown = 0

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go policy.Run(ctx)

	for _, id := range []int{1, 2} {
		if err := policy.Offer(ctx, domain.Phrase{
			OrderID:        id,
			Text:           "Бери",
			Action:         domain.ActionRecommend,
			AvailableUntil: time.Now().Add(time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}

	waitCtx, waitCancel := context.WithTimeout(ctx, 2*time.Second)
	defer waitCancel()
	if err := policy.WaitIdle(waitCtx); err != nil {
		t.Fatal(err)
	}

	records := recorder.snapshot()
	if len(records) != 2 || records[0].OrderID != 1 || records[1].OrderID != 2 {
		t.Fatalf("records: %+v", records)
	}
}

func TestPolicyQuietDropsPhrases(t *testing.T) {
	recorder := &recordingRecorder{}
	policy := NewPolicy(&fakeSpeaker{}, recorder, fakeClock{})
	policy.SetQuiet(true)

	if err := policy.Offer(context.Background(), domain.Phrase{OrderID: 1}); err != nil {
		t.Fatal(err)
	}
	if len(recorder.snapshot()) != 0 {
		t.Fatal("quiet mode must not record")
	}
}

func TestPolicyDropsExpiredByEventTime(t *testing.T) {
	policy := NewPolicy(&fakeSpeaker{}, &recordingRecorder{}, fakeClock{})
	eventTS := time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local)

	if err := policy.Offer(context.Background(), domain.Phrase{
		OrderID:        1,
		EventTS:        eventTS,
		AvailableUntil: eventTS.Add(-time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	policy.mu.Lock()
	defer policy.mu.Unlock()
	if len(policy.queue) != 0 {
		t.Fatalf("expired phrase must be dropped, queue: %+v", policy.queue)
	}
}

func TestPolicyDropsExpiredByDataTime(t *testing.T) {
	policy := NewPolicy(&fakeSpeaker{}, &recordingRecorder{}, fakeClock{})
	eventTS := time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local)

	// Следующий снимок ленты уже прошёл: заказ считается ушедшим.
	policy.SetNow(eventTS.Add(2 * time.Second))
	if err := policy.Offer(context.Background(), domain.Phrase{
		OrderID:        1,
		EventTS:        eventTS,
		AvailableUntil: eventTS.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	policy.mu.Lock()
	defer policy.mu.Unlock()
	if len(policy.queue) != 0 {
		t.Fatalf("expired phrase must be dropped, queue: %+v", policy.queue)
	}
}

func TestPolicyKeepsPhraseWithinDataTime(t *testing.T) {
	policy := NewPolicy(&fakeSpeaker{}, &recordingRecorder{}, fakeClock{})
	eventTS := time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local)

	policy.SetNow(eventTS)
	if err := policy.Offer(context.Background(), domain.Phrase{
		OrderID:        1,
		EventTS:        eventTS,
		AvailableUntil: eventTS.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	policy.mu.Lock()
	defer policy.mu.Unlock()
	if len(policy.queue) != 1 {
		t.Fatalf("unexpired phrase must stay, queue: %+v", policy.queue)
	}
}

func TestPolicyQueueLimitKeepsBest(t *testing.T) {
	policy := NewPolicy(&fakeSpeaker{}, &recordingRecorder{}, fakeClock{})
	policy.speaking = true // имитируем занятость, воркер не нужен
	policy.maxQueue = 2

	for _, rate := range []float64{100, 300, 200} {
		if err := policy.Offer(context.Background(), domain.Phrase{
			OrderID: int(rate),
			Rate:    rate,
		}); err != nil {
			t.Fatal(err)
		}
	}

	policy.mu.Lock()
	defer policy.mu.Unlock()
	if len(policy.queue) != 2 {
		t.Fatalf("queue length: got %d, want 2", len(policy.queue))
	}
	if policy.queue[0].Rate != 300 || policy.queue[1].Rate != 200 {
		t.Fatalf("queue: %+v", policy.queue)
	}
}

type blockingSpeaker struct {
	started chan string
}

func (s *blockingSpeaker) Speak(ctx context.Context, phrase domain.Phrase, onStart func(time.Time)) error {
	onStart(time.Now())
	s.started <- phrase.Text
	<-ctx.Done()
	return ctx.Err()
}

func TestPolicyInterruptsMuchBetterPhrase(t *testing.T) {
	speaker := &blockingSpeaker{started: make(chan string, 2)}
	policy := NewPolicy(speaker, &recordingRecorder{}, fakeClock{})
	policy.cooldown = 0
	policy.interruptGap = 0

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go policy.Run(ctx)

	if err := policy.Offer(ctx, domain.Phrase{
		OrderID:        1,
		Text:           "первая",
		Rate:           100,
		AvailableUntil: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case text := <-speaker.started:
		if text != "первая" {
			t.Fatalf("started: %q", text)
		}
	case <-time.After(time.Second):
		t.Fatal("first phrase did not start")
	}

	if err := policy.Offer(ctx, domain.Phrase{
		OrderID:        2,
		Text:           "вторая",
		Rate:           200,
		AvailableUntil: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case text := <-speaker.started:
		if text != "вторая" {
			t.Fatalf("started: %q", text)
		}
	case <-time.After(time.Second):
		t.Fatal("second phrase did not start")
	}
}
