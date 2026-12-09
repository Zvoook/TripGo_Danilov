package positions

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type job struct {
	trip    tripdomain.StaleTrip
	started bool
	scan    trace.SpanContext
}

type queue struct {
	mu       sync.Mutex
	ready    *sync.Cond
	waiting  []*job
	pending  map[uuid.UUID]*job
	capacity int
	closed   bool
	interval time.Duration
	now      func() time.Time
	sent     map[uuid.UUID]time.Time
}

func newQueue(size int) *queue {
	q := &queue{capacity: size, pending: make(map[uuid.UUID]*job), sent: make(map[uuid.UUID]time.Time), now: time.Now}
	q.ready = sync.NewCond(&q.mu)
	return q
}

func compareJobs(a, b *job) int {
	if order := a.trip.LastActivityAt.Compare(b.trip.LastActivityAt); order != 0 {
		return order
	}
	return bytes.Compare(a.trip.ID[:], b.trip.ID[:])
}

// enqueue возвращает результат постановки и вытесненную задачу, если она была.
func (q *queue) enqueue(trip tripdomain.StaleTrip, scan trace.SpanContext) (enqueueResult, *job) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return dropped, nil
	}
	now := q.now()
	for id, at := range q.sent {
		if !now.Before(at.Add(q.interval)) {
			delete(q.sent, id)
		}
	}
	if _, exists := q.sent[trip.ID]; exists {
		return duplicate, nil
	}
	if _, exists := q.pending[trip.ID]; exists {
		return duplicate, nil
	}

	task := &job{trip: trip, scan: scan}
	var evicted *job
	if len(q.waiting) == q.capacity {
		if q.capacity == 0 || !trip.LastActivityAt.Before(q.waiting[len(q.waiting)-1].trip.LastActivityAt) {
			return dropped, nil
		}
		evicted = q.waiting[len(q.waiting)-1]
		q.waiting = slices.Delete(q.waiting, len(q.waiting)-1, len(q.waiting))
		delete(q.pending, evicted.trip.ID)
	}

	// Первая задача в срезе самая старая, последняя самая свежая.
	index, _ := slices.BinarySearchFunc(q.waiting, task, compareJobs)
	q.waiting = slices.Insert(q.waiting, index, task)
	q.pending[trip.ID] = task
	q.ready.Signal()
	return queued, evicted
}

func (q *queue) Cancel(tripID uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if task, exists := q.pending[tripID]; exists && !task.started {
		index := slices.Index(q.waiting, task)
		q.waiting = slices.Delete(q.waiting, index, index+1)
		delete(q.pending, tripID)
		return true
	}
	return false
}

// allowSend отсчитывает паузу от начала отправки, включая ожидание в очереди.
func (q *queue) allowSend(tripID uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	if at, exists := q.sent[tripID]; exists && now.Before(at.Add(q.interval)) {
		return false
	}
	q.sent[tripID] = now
	return true
}

func (q *queue) take(ctx context.Context) (*job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// Отмена будит воркера, даже если сканер ничего не поставил в очередь.
	stop := context.AfterFunc(ctx, func() {
		q.mu.Lock()
		q.ready.Broadcast()
		q.mu.Unlock()
	})
	defer stop()
	for len(q.waiting) == 0 && !q.closed && ctx.Err() == nil {
		q.ready.Wait()
	}
	if ctx.Err() != nil || len(q.waiting) == 0 {
		return nil, false
	}
	task := q.waiting[0]
	q.waiting = slices.Delete(q.waiting, 0, 1)
	task.started = true
	return task, true
}

func (q *queue) finish(task *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending[task.trip.ID] == task {
		delete(q.pending, task.trip.ID)
	}
}

func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.ready.Broadcast()
}

func (q *queue) size() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.waiting)
}
