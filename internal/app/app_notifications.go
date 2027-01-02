package app

import (
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// SetNotificationService attaches the Wails v3 native notification service.
// Kept as a package-level function so Wails does not bind it as a method on App
// (which would register NotificationService as both a service and a model).
func SetNotificationService(a *App, svc *notifications.NotificationService) {
	a.notifSvc = svc
}

// SendNativeNotification displays a native OS notification using Wails v3's
// built-in notifications service.
func (a *App) SendNativeNotification(title, body string) error {
	if a.notifSvc == nil {
		return errors.New("notification service not initialized")
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return errors.New("notification title cannot be empty")
	}
	return a.notifSvc.SendNotification(notifications.NotificationOptions{
		ID:    uuid.NewString(),
		Title: cleanTitle,
		Body:  strings.TrimSpace(body),
	})
}
