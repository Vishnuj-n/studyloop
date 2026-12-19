package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestResolveAppDir_Dev(t *testing.T) {
	origEnv := os.Getenv("APP_ENV")
	defer func() {
		_ = os.Setenv("APP_ENV", origEnv)
	}()

	_ = os.Setenv("APP_ENV", "dev")
	dir, err := ResolveAppDir()
	if err != nil {
		t.Fatalf("ResolveAppDir() failed in dev mode: %v", err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd() failed: %v", err)
	}

	expected := filepath.Join(wd, "dev_data")
	if dir != expected {
		t.Errorf("ResolveAppDir() = %q, expected %q", dir, expected)
	}
}

func TestResolveAppDir_Prod(t *testing.T) {
	origEnv := os.Getenv("APP_ENV")
	defer func() {
		_ = os.Setenv("APP_ENV", origEnv)
	}()

	_ = os.Setenv("APP_ENV", "production")
	dir, err := ResolveAppDir()
	if err != nil {
		t.Fatalf("ResolveAppDir() failed in production mode: %v", err)
	}
	if dir == "" {
		t.Fatal("ResolveAppDir() returned empty directory in production mode")
	}
}

func TestResolveAppDir_UnsetDefaultsToProd(t *testing.T) {
	origEnv := os.Getenv("APP_ENV")
	defer func() {
		_ = os.Setenv("APP_ENV", origEnv)
	}()

	_ = os.Unsetenv("APP_ENV")
	dir, err := ResolveAppDir()
	if err != nil {
		t.Fatalf("ResolveAppDir() failed when APP_ENV unset: %v", err)
	}
	if dir == "" {
		t.Fatal("ResolveAppDir() returned empty directory")
	}
	if os.Getenv("APP_ENV") != "production" {
		t.Errorf("expected APP_ENV to be set to production, got %q", os.Getenv("APP_ENV"))
	}
}

func TestResolvePaths(t *testing.T) {
	dbPath, err := ResolveDBPath()
	if err != nil {
		t.Fatalf("ResolveDBPath() failed: %v", err)
	}
	if filepath.Base(dbPath) != "Studyloop.db" {
		t.Errorf("ResolveDBPath base = %q, expected Studyloop.db", filepath.Base(dbPath))
	}

	sessionPath, err := ResolveSessionPath()
	if err != nil {
		t.Fatalf("ResolveSessionPath() failed: %v", err)
	}
	if filepath.Base(sessionPath) != "session.json" {
		t.Errorf("ResolveSessionPath base = %q, expected session.json", filepath.Base(sessionPath))
	}

	uploadDir, err := ResolveNotebookDir()
	if err != nil {
		t.Fatalf("ResolveNotebookDir() failed: %v", err)
	}
	if filepath.Base(uploadDir) != "uploads" {
		t.Errorf("ResolveNotebookDir base = %q, expected uploads", filepath.Base(uploadDir))
	}
}

func TestBootstrap_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	_, err := Bootstrap(ctx)
	if err == nil {
		t.Fatal("expected Bootstrap to fail with cancelled context, got nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled error, got %v", err)
	}
}

func TestBootstrap_Success(t *testing.T) {
	tempDir := t.TempDir()
	origEnv := os.Getenv("APP_ENV")
	defer func() {
		_ = os.Setenv("APP_ENV", origEnv)
	}()

	_ = os.Setenv("APP_ENV", "dev")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := Bootstrap(ctx)
	if err != nil {
		t.Fatalf("Bootstrap failed: %v", err)
	}
	defer func() {
		if res.backupCancel != nil {
			res.backupCancel()
		}
		if res.Repo != nil {
			_ = res.Repo.Close()
		}
	}()

	if res.Repo == nil {
		t.Error("expected res.Repo to be non-nil")
	}
	if res.RetrievalEngine == nil {
		t.Error("expected res.RetrievalEngine to be non-nil")
	}
	if res.FastLLMProvider == nil {
		t.Error("expected res.FastLLMProvider to be non-nil")
	}
	if res.HeavyLLMProvider == nil {
		t.Error("expected res.HeavyLLMProvider to be non-nil")
	}
	if res.Scheduler == nil {
		t.Error("expected res.Scheduler to be non-nil")
	}
	if res.NotebookService == nil {
		t.Error("expected res.NotebookService to be non-nil")
	}
	if res.StudyService == nil {
		t.Error("expected res.StudyService to be non-nil")
	}
	if res.NotebookUploadDir == "" {
		t.Error("expected res.NotebookUploadDir to be non-empty")
	}
	_ = tempDir
}
