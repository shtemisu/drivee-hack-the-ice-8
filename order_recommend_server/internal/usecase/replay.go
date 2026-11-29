package usecase

import (
	"context"
	"sort"
	"sync"
	"time"

	"personal-ai-assistant/internal/domain"
)

// Replay проигрывает смену: загружает её через ShiftRepository,
// объединяет ленту и уведомления по времени и отдаёт в Recommend.
type Replay struct {
	repository ShiftRepository
	recommend  *Recommend

	// HTTP может вызвать Run параллельно. Сессия Recommend хранит
	// состояние смены, поэтому прогоны сериализуем.
	mu sync.Mutex
}

func NewReplay(repository ShiftRepository, recommend *Recommend) *Replay {
	return &Replay{repository: repository, recommend: recommend}
}

func (r *Replay) Run(ctx context.Context, shiftID, limit int) (Stats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	shift, err := r.repository.LoadShift(ctx, shiftID)
	if err != nil {
		return Stats{}, err
	}

	if err := r.recommend.StartSession(ctx, shift); err != nil {
		return Stats{}, err
	}
	defer r.recommend.EndSession(shiftID)

	type timelineEvent struct {
		ts    time.Time
		feed  *domain.FeedSnapshot
		notif *domain.Notification
	}

	events := make([]timelineEvent, 0, len(shift.Feed)+len(shift.Notifications))
	for i := range shift.Feed {
		events = append(events, timelineEvent{ts: shift.Feed[i].TS, feed: &shift.Feed[i]})
	}
	for i := range shift.Notifications {
		events = append(events, timelineEvent{ts: shift.Notifications[i].SentTS, notif: &shift.Notifications[i]})
	}

	sort.SliceStable(events, func(i, j int) bool {
		if events[i].ts.Equal(events[j].ts) {
			return events[i].feed != nil && events[j].notif != nil
		}
		return events[i].ts.Before(events[j].ts)
	})

	if limit > 0 && len(events) > limit {
		events = events[:limit]
	}

	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return r.recommend.Stats(shiftID), err
		}
		if event.feed != nil {
			if err := r.recommend.OnFeed(ctx, *event.feed); err != nil {
				return r.recommend.Stats(shiftID), err
			}
			continue
		}
		if err := r.recommend.OnNotification(ctx, *event.notif); err != nil {
			return r.recommend.Stats(shiftID), err
		}
	}

	return r.recommend.Stats(shiftID), nil
}
