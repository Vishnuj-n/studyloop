package events

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Emitter abstracts Wails event emission so services can be tested without Wails.
type Emitter interface {
	Emit(event string, data any)
}

// WailsEmitter implements Emitter using the live Wails runtime.
type WailsEmitter struct{}

// NewWailsEmitter creates an emitter backed by the Wails runtime.
func NewWailsEmitter() *WailsEmitter {
	return &WailsEmitter{}
}

func (e *WailsEmitter) Emit(event string, data any) {
	if wailsApp := application.Get(); wailsApp != nil {
		wailsApp.Event.Emit(event, data)
	}
}

// Noop is a no-op emitter suitable for unit tests.
type Noop struct{}

func (Noop) Emit(_ string, _ any) {}
