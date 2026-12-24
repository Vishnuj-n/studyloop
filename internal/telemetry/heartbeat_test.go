package telemetry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"ai-tutor/internal/db"
	"ai-tutor/internal/models"
)

func TestSendHeartbeat_Success(t *testing.T) {
	received := make(chan HeartbeatPayload, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var payload HeartbeatPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		received <- payload
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	t.Setenv("TELEMETRY_ENDPOINT_URL", server.URL)
	t.Setenv("TELEMETRY_ANON_KEY", "test-anon-key")

	tempDB := "test_heartbeat.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	// Ensure user settings exists with an anonymous_user_id
	settings := models.UserSettings{
		AnonymousUserID: "test-uuid-12345",
	}
	if err := repo.UpdateUserSettings(settings); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	SendHeartbeat(repo, "1.4.1")

	select {
	case p := <-received:
		if p.InstallationID != "test-uuid-12345" {
			t.Errorf("expected installation_id 'test-uuid-12345', got %q", p.InstallationID)
		}
		if p.Event != "app_started" {
			t.Errorf("expected event 'app_started', got %q", p.Event)
		}
		if p.AppVersion != "1.4.1" {
			t.Errorf("expected version '1.4.1', got %q", p.AppVersion)
		}
		if p.Platform == "" || p.Architecture == "" {
			t.Errorf("expected non-empty platform and architecture, got %s/%s", p.Platform, p.Architecture)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for telemetry ping")
	}
}

func TestSendHeartbeat_ServerDownFailSilent(t *testing.T) {
	// Point to closed/invalid server port
	t.Setenv("TELEMETRY_ENDPOINT_URL", "http://127.0.0.1:54321/rest/v1/app_telemetry")

	tempDB := "test_heartbeat_silent.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	// Should not panic or block
	SendHeartbeat(repo, "1.4.1")
	time.Sleep(50 * time.Millisecond)
}

type recordingRoundTripper struct {
	reqCount int
}

func (r *recordingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.reqCount++
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       http.NoBody,
		Header:     make(http.Header),
	}, nil
}

func TestSendHeartbeat_NoEndpointInTestsSkipsProductionTarget(t *testing.T) {
	// Ensure no custom endpoint is set
	_ = os.Unsetenv("TELEMETRY_ENDPOINT_URL")

	tempDB := "test_heartbeat_skip.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	// Ensure known AnonymousUserID is present
	settings := models.UserSettings{
		AnonymousUserID: "test-uuid-skip-production",
	}
	if err := repo.UpdateUserSettings(settings); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	recorder := &recordingRoundTripper{}
	oldClient := telemetryHTTPClient
	telemetryHTTPClient = &http.Client{
		Transport: recorder,
		Timeout:   3 * time.Second,
	}
	defer func() {
		telemetryHTTPClient = oldClient
	}()

	// Calling SendHeartbeat without TELEMETRY_ENDPOINT_URL in test mode should exit early and not reach production
	SendHeartbeat(repo, "1.4.1")
	time.Sleep(50 * time.Millisecond)

	if recorder.reqCount != 0 {
		t.Errorf("expected 0 HTTP requests when TELEMETRY_ENDPOINT_URL is unset in test mode, got %d", recorder.reqCount)
	}
}

func TestSendErrorEvent_Success(t *testing.T) {
	received := make(chan HeartbeatPayload, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var payload HeartbeatPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		received <- payload
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	t.Setenv("TELEMETRY_ENDPOINT_URL", server.URL)
	t.Setenv("TELEMETRY_ANON_KEY", "test-anon-key")

	tempDB := "test_error_event.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	settings := models.UserSettings{
		AnonymousUserID: "test-uuid-error-123",
	}
	if err := repo.UpdateUserSettings(settings); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	SendErrorEvent(repo, "v1.4.2", "C:\\Users\\alice\\project\\db_init")

	select {
	case p := <-received:
		if p.InstallationID != "test-uuid-error-123" {
			t.Errorf("expected installation_id 'test-uuid-error-123', got %q", p.InstallationID)
		}
		if p.Event != "app_error:db_init" {
			t.Errorf("expected event 'app_error:db_init', got %q", p.Event)
		}
		if p.AppVersion != "1.4.2" {
			t.Errorf("expected version '1.4.2', got %q", p.AppVersion)
		}
		if p.Platform == "" || p.Architecture == "" {
			t.Errorf("expected non-empty platform and architecture, got %s/%s", p.Platform, p.Architecture)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error telemetry event")
	}
}

func TestSendErrorEvent_ServerDownFailSilent(t *testing.T) {
	t.Setenv("TELEMETRY_ENDPOINT_URL", "http://127.0.0.1:54321/rest/v1/app_telemetry")

	tempDB := "test_error_event_silent.db"
	_ = os.Remove(tempDB)
	defer func() { _ = os.Remove(tempDB) }()

	repo, err := db.Init(tempDB, "")
	if err != nil {
		t.Fatalf("failed to init test db: %v", err)
	}
	defer func() { _ = repo.Close() }()

	settings := models.UserSettings{
		AnonymousUserID: "test-uuid-error-silent",
	}
	if err := repo.UpdateUserSettings(settings); err != nil {
		t.Fatalf("failed to update user settings: %v", err)
	}

	// Should not panic or block
	SendErrorEvent(repo, "1.4.2", "llm_stream")
	SendErrorEvent(nil, "1.4.2", "nil_repo")
	time.Sleep(50 * time.Millisecond)
}

func TestSanitizeErrorSource(t *testing.T) {
	longInput := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_extra_tail_that_should_be_truncated"
	gotLong := sanitizeErrorSource(longInput)
	if len(gotLong) > maxErrorSourceLen {
		t.Fatalf("expected length <= %d, got %d (%q)", maxErrorSourceLen, len(gotLong), gotLong)
	}

	cases := []struct {
		in   string
		want string
	}{
		{"", "unknown"},
		{"   ", "unknown"},
		{"panic_recovery", "panic_recovery"},
		{"/home/user/app/internal/db/sqlite.go", "sqlite.go"},
		{"C:\\Users\\alice\\secret\\handler", "handler"},
		{"frontend: unhandled rejection!", "frontend_unhandled_rejection"},
	}

	for _, tc := range cases {
		if got := sanitizeErrorSource(tc.in); got != tc.want {
			t.Errorf("sanitizeErrorSource(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

