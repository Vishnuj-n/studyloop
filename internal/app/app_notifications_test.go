package app

import "testing"

func TestSendNativeNotificationValidation(t *testing.T) {
	a := NewApp()

	if err := a.SendNativeNotification("Test", "Body"); err == nil {
		t.Fatal("expected error when notification service is not initialized")
	}
}
