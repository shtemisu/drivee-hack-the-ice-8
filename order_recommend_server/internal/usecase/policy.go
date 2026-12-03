package usecase

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"personal-ai-assistant/internal/domain"
)

// Policy — политика озвучки. Реализует PhraseSink:
// очередь, кулдаун, тихий режим и прерывание.
type Policy struct {
	speaker  Speaker
	recorder Recorder
	clock    Clock

	cooldown        time.Duration
	maxQueue        int
	interruptFactor float64
	interruptWindow time.Duration
	interruptGap    time.Duration

	mu            sync.Mutex
	queue         []domain.Phrase
	speaking      bool
	current       *domain.Phrase
	currentStart  time.Time
	currentCancel context.CancelFunc
	nextAllowed   time.Time
	interrupted   bool
	quiet         bool
	lastErr       error

	wake chan struct{}
}

func NewPolicy(speaker Speaker, recorder Recorder, clock Clock) *Policy {
	return &Policy{
		speaker:         speaker,
		recorder:        recorder,
		clock:           clock,
		cooldown:        1500 * time.Millisecond,
		maxQueue:        2,
		interruptFactor: 1.25,
		interruptWindow: time.Second,
		interruptGap:    300 * time.Millisecond,
		wake:            make(chan struct{}, 1),
	}
}

// Run — воркер политики. Работает до отмены контекста.
func (p *Policy) Run(ctx context.Context) {
	for {
		p.mu.Lock()
		if ctx.Err() != nil {
			p.mu.Unlock()
			return
		}
		if p.quiet || p.speaking || len(p.queue) == 0 {
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-p.wake:
			}
			continue
		}

		now := p.clock.Now()
		if now.Before(p.nextAllowed) {
			wait := p.nextAllowed.Sub(now)
			p.mu.Unlock()

			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			case <-p.wake:
				timer.Stop()
			}
			continue
		}

		phrase := p.queue[0]
		p.queue = p.queue[1:]

		// В replay проверяем TTL по времени события, а не по стенным часам:
		// данные проигрываются из 2025 года, реальное время — 2026-е.
		if !phrase.AvailableUntil.IsZero() && phrase.EventTS.After(phrase.AvailableUntil) {
			p.mu.Unlock()
			continue
		}

		speakCtx, cancel := context.WithCancel(ctx)
		p.speaking = true
		p.current = &phrase
		p.currentStart = now
		p.currentCancel = cancel
		p.interrupted = false
		p.mu.Unlock()

		err := p.speaker.Speak(speakCtx, phrase, func(started time.Time) {
			p.mu.Lock()
			p.currentStart = started
			p.mu.Unlock()

			text := phrase.Speech
			if text == "" {
				text = phrase.Text
			}
			_ = p.recorder.Record(speakCtx, Record{
				TS:      phrase.EventTS,
				OrderID: phrase.OrderID,
				Action:  phrase.Action,
				Text:    text,
				RealTS:  started,
				Bid:     phrase.Bid,
			})
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			p.mu.Lock()
			p.lastErr = err
			p.mu.Unlock()
		}

		cancel()

		p.mu.Lock()
		interrupted := p.interrupted
		p.speaking = false
		p.current = nil
		p.currentCancel = nil
		if interrupted {
			p.nextAllowed = p.clock.Now().Add(p.interruptGap)
		} else {
			p.nextAllowed = p.clock.Now().Add(p.cooldown)
		}
		p.mu.Unlock()

		p.signal()
	}
}

// Offer реализует PhraseSink. Выброшенная фраза — не ошибка.
func (p *Policy) Offer(ctx context.Context, phrase domain.Phrase) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	now := p.clock.Now()
	// TTL в replay считается по времени события; см. комментарий в Run.
	if !phrase.AvailableUntil.IsZero() && phrase.EventTS.After(phrase.AvailableUntil) {
		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.quiet {
		return nil
	}

	if p.speaking && p.shouldInterruptLocked(phrase, now) {
		p.interrupted = true
		p.queue = []domain.Phrase{phrase}
		if p.currentCancel != nil {
			p.currentCancel()
		}
		p.signal()
		return nil
	}

	p.enqueueLocked(phrase)
	p.signal()
	return nil
}

func (p *Policy) shouldInterruptLocked(newPhrase domain.Phrase, now time.Time) bool {
	if p.current == nil || p.current.Rate <= 0 {
		return false
	}
	if newPhrase.Rate < p.current.Rate*p.interruptFactor {
		return false
	}
	if p.currentStart.IsZero() {
		return true
	}
	return now.Sub(p.currentStart) < p.interruptWindow
}

func (p *Policy) enqueueLocked(phrase domain.Phrase) {
	if len(p.queue) < p.maxQueue {
		p.queue = append(p.queue, phrase)
		p.sortQueueLocked()
		return
	}

	// Очередь заполнена: заменяем худшую фразу, если новая лучше.
	worst := p.queue[len(p.queue)-1]
	if betterPhrase(phrase, worst) {
		p.queue[len(p.queue)-1] = phrase
		p.sortQueueLocked()
	}
}

func (p *Policy) sortQueueLocked() {
	sort.SliceStable(p.queue, func(i, j int) bool {
		return betterPhrase(p.queue[i], p.queue[j])
	})
}

func betterPhrase(a, b domain.Phrase) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	if a.Rate != b.Rate {
		return a.Rate > b.Rate
	}
	return a.EventTS.Before(b.EventTS)
}

// SetQuiet включает/выключает тихий режим. Очередь очищается,
// текущая фраза останавливается.
func (p *Policy) SetQuiet(quiet bool) {
	p.mu.Lock()
	p.quiet = quiet
	if quiet {
		p.queue = nil
		if p.currentCancel != nil {
			p.currentCancel()
		}
	}
	p.mu.Unlock()

	if !quiet {
		p.signal()
	}
}

// State — снимок политики для session.state в WebSocket.
func (p *Policy) State() (quiet, speaking bool, queue int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.quiet, p.speaking, len(p.queue)
}

// Err возвращает последнюю ошибку спикера (например, недоступен TTS).
func (p *Policy) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

// WaitIdle ждёт, пока очередь опустеет и ассистент договорит.
func (p *Policy) WaitIdle(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		p.mu.Lock()
		idle := !p.speaking && len(p.queue) == 0
		p.mu.Unlock()
		if idle {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (p *Policy) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}
