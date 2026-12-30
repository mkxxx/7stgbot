package tgsrv

import (
	"sync"
)

type Broadcaster[T any] struct {
	mu      sync.RWMutex
	subs    map[chan T]struct{}
	bufSize int
}

func NewBroadcaster[T any](bufSize int) *Broadcaster[T] {
	return &Broadcaster[T]{
		subs:    make(map[chan T]struct{}),
		bufSize: bufSize,
	}
}

func (b *Broadcaster[T]) Subscribe() chan T {
	ch := make(chan T, b.bufSize)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *Broadcaster[T]) Unsubscribe(ch chan T) {
	b.mu.Lock()
	if _, ok := b.subs[ch]; ok {
		delete(b.subs, ch)
		close(ch)
	}
	b.mu.Unlock()
}

// Send отправляет сообщение всем текущим подписчикам.
func (b *Broadcaster[T]) Send(msg T) {
	b.mu.RLock()
	subs := make([]chan T, 0, len(b.subs))
	for ch := range b.subs {
		subs = append(subs, ch)
	}
	b.mu.RUnlock()

	for _, ch := range subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

type SimpleBroadcaster[T any] struct {
	subs    map[chan T]struct{}
	bufSize int
}

func NewSimpleBroadcaster[T any](bufSize int) *SimpleBroadcaster[T] {
	return &SimpleBroadcaster[T]{
		subs:    make(map[chan T]struct{}),
		bufSize: bufSize,
	}
}

func (b *SimpleBroadcaster[T]) Subscribe() chan T {
	ch := make(chan T, b.bufSize)
	b.subs[ch] = struct{}{}
	return ch
}

// Send отправляет сообщение всем текущим подписчикам.
func (b *SimpleBroadcaster[T]) Send(msg T) {
	for ch := range b.subs {
		select {
		case ch <- msg:
		default:
		}
	}
}
