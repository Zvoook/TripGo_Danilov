package watch

import (
	"sync"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

// Hub раздаёт сохранённые координаты открытым подпискам.
// У каждого подписчика свой буфер. Если он заполнился, соединение закрывается,
// чтобы медленный клиент не держал остальных и не копил память.
type Hub struct {
	mu     sync.Mutex
	buffer int
	closed bool
	nextID uint64
	trips  map[uuid.UUID]map[uint64]*subscriber
}

type subscriber struct {
	id     uint64
	ch     chan tripdomain.Position
	done   chan struct{}
	closed bool
}

func NewHub(buffer int) *Hub {
	if buffer < 1 {
		buffer = 1
	}
	return &Hub{
		buffer: buffer,
		trips:  map[uuid.UUID]map[uint64]*subscriber{},
	}
}

func (h *Hub) Subscribe(tripID uuid.UUID) (<-chan tripdomain.Position, <-chan struct{}, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		ch := make(chan tripdomain.Position)
		close(ch)
		done := make(chan struct{})
		close(done)
		return ch, done, func() {}
	}
	h.nextID++
	sub := &subscriber{id: h.nextID, ch: make(chan tripdomain.Position, h.buffer), done: make(chan struct{})}
	subs := h.trips[tripID]
	if subs == nil {
		subs = map[uint64]*subscriber{}
		h.trips[tripID] = subs
	}
	subs[sub.id] = sub
	return sub.ch, sub.done, func() { h.remove(tripID, sub.id) }
}

func (h *Hub) Publish(position tripdomain.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	for id, sub := range h.trips[position.TripID] {
		if !h.send(sub, position) {
			h.closeSubscriber(position.TripID, id, sub)
		}
	}
}

func (h *Hub) CloseTrip(tripID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, sub := range h.trips[tripID] {
		h.closeSubscriber(tripID, id, sub)
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for tripID, subs := range h.trips {
		for id, sub := range subs {
			h.closeSubscriber(tripID, id, sub)
		}
	}
}

func (h *Hub) send(sub *subscriber, position tripdomain.Position) bool {
	if sub.closed {
		return false
	}
	select {
	case sub.ch <- position:
		return true
	default:
		return false
	}
}

func (h *Hub) remove(tripID uuid.UUID, id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub := h.trips[tripID][id]
	if sub == nil {
		return
	}
	h.closeSubscriber(tripID, id, sub)
}

func (h *Hub) closeSubscriber(tripID uuid.UUID, id uint64, sub *subscriber) {
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
		close(sub.done)
	}
	delete(h.trips[tripID], id)
	if len(h.trips[tripID]) == 0 {
		delete(h.trips, tripID)
	}
}
