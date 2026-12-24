package events

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Emitter abstracts Wails event emission so services can be tested without Wails.
type Emitter interface {
	Emit(event string, data any)
}

// WailsEmitter implements Emitter using the live Wails runtime context.
type WailsEmitter struct {
	ctx context.Context
}

// NewWailsEmitter creates an emitter backed by the Wails app context.
func NewWailsEmitter(ctx context.Context) *WailsEmitter {
	return &WailsEmitter{ctx: ctx}
}

func (e *WailsEmitter) Emit(event string, data any) {
	if wailsApp := application.Get(); wailsApp != nil {
		wailsApp.Event.Emit(event, data)
	}
}

// Noop is a no-op emitter suitable for unit tests.
type Noop struct{}

func (Noop) Emit(_ string, _ any) {}
