package main

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"ai-tutor/internal/app"
	appRuntime "ai-tutor/internal/runtime"
	"ai-tutor/internal/utils"

	"github.com/joho/godotenv"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed all:frontend/dist
var assets embed.FS

type wailsSlogHandler struct{}

func (h *wailsSlogHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *wailsSlogHandler) Handle(_ context.Context, r slog.Record) error {
	msg := r.Message
	r.Attrs(func(attr slog.Attr) bool {
		msg += fmt.Sprintf(" %s=%v", attr.Key, attr.Value.Any())
		return true
	})
	switch {
	case r.Level >= slog.LevelError:
		utils.Errorf("[WAILS] %s", msg)
	case r.Level >= slog.LevelWarn:
		utils.Warnf("[WAILS] %s", msg)
	case r.Level >= slog.LevelInfo:
		utils.Infof("[WAILS] %s", msg)
	default:
		utils.Debugf("[WAILS:DEBUG] %s", msg)
	}
	return nil
}

func (h *wailsSlogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *wailsSlogHandler) WithGroup(_ string) slog.Handler      { return h }

func writeCrashLog(appDir string, recovered any, stack []byte) {
	crashPath := "crash.log"
	if appDir != "" {
		logDir := filepath.Join(appDir, "logs")
		if err := os.MkdirAll(logDir, 0755); err == nil {
			crashPath = filepath.Join(logDir, "crash.log")
		}
	}
	f, err := os.OpenFile(crashPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "[%s] PANIC: %v\n%s\n", time.Now().Format(time.RFC3339), recovered, string(stack))
}

func main() {
	_ = godotenv.Load()

	appDir, appDirErr := appRuntime.ResolveAppDir()
	if appDirErr == nil {
		if logErr := utils.InitMultiFileLogger(appDir); logErr != nil {
			println("Logger init error:", logErr.Error())
		}
	} else {
		println("ResolveAppDir error:", appDirErr.Error())
	}

	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			utils.Errorf("panic recovered in main: %v\n%s", r, string(stack))
			writeCrashLog(appDir, r, stack)
			utils.CloseMultiFileLogger()
		}
	}()

	// Create an instance of the app structure and Wails v3 built-in notifications service
	a := app.NewApp()
	notifSvc := notifications.New()
	app.SetNotificationService(a, notifSvc)

	lockID := "8f4e2a1b-9c3d-4e5f-b6a7-1c2d3e4f5a6b"
	var winOpts application.WindowsOptions
	if os.Getenv("APP_ENV") == "dev" {
		lockID = "studyloop-dev-instance-lock"
		if dataDir := os.Getenv("STUDYLOOP_WEBVIEW_DATA_DIR"); dataDir != "" {
			winOpts.WebviewUserDataPath = dataDir
		}
		if args := strings.Fields(os.Getenv("STUDYLOOP_WEBVIEW_ARGS")); len(args) > 0 {
			winOpts.AdditionalBrowserArgs = args
		}
	}

	var mainWindow *application.WebviewWindow

	notifSvc.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error != nil {
			utils.Warnf("[NOTIFICATIONS] Response error: %v", result.Error)
			return
		}
		if mainWindow != nil {
			mainWindow.UnMinimise()
			mainWindow.Show()
			mainWindow.Focus()
		}
	})

	// Create application with options
	wailsApp := application.New(application.Options{
		Name:        "Studyloop",
		Description: "A Persistent Guided Study Queue application",
		Logger:      slog.New(&wailsSlogHandler{}),
		Windows:     winOpts,
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: lockID,
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				// ponytail: focus existing window if user opens executable again
				if mainWindow != nil {
					mainWindow.UnMinimise()
					mainWindow.Show()
				}
			},
		},
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(assets),
			Middleware: customAssetMiddleware(a),
		},
		Services: []application.Service{
			application.NewService(a),
			application.NewService(notifSvc),
		},
	})

	mainWindow = wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Studyloop",
		Width:            1024,
		Height:           768,
		StartState:       application.WindowStateMaximised,
		BackgroundColour: application.NewRGBA(249, 249, 251, 255),
		URL:              "/",
	})

	err := wailsApp.Run()
	if err != nil {
		utils.Errorf("wailsApp.Run failed: %v", err)
		println("Error:", err.Error())
	}
}

func customAssetMiddleware(a *app.App) application.Middleware {
	return func(next http.Handler) http.Handler {
		return customAssetHandlerWithNext(a, next)
	}
}

func customAssetHandler(a *app.App) http.Handler {
	return customAssetHandlerWithNext(a, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
}

func customAssetHandlerWithNext(a *app.App, next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/notebooks/") {
			if a == nil {
				utils.Warnf("[customAssetHandler] Service unavailable: app is nil")
				http.Error(rw, "notebook directory unavailable", http.StatusServiceUnavailable)
				return
			}
			uploadDir := a.GetNotebookUploadDir()
			if uploadDir == "" {
				utils.Warnf("[customAssetHandler] Service unavailable: upload dir empty")
				http.Error(rw, "notebook directory unavailable", http.StatusServiceUnavailable)
				return
			}

			if req.Method != http.MethodGet {
				utils.Warnf("[customAssetHandler] Rejected method: %s", req.Method)
				rw.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			fs := noDirListingFS{fs: http.Dir(uploadDir)}
			http.StripPrefix("/notebooks/", http.FileServer(fs)).ServeHTTP(rw, req)
			return
		}

		if strings.HasPrefix(req.URL.Path, "/note-assets/") || strings.HasPrefix(req.URL.Path, "/notes/") {
			if a == nil {
				utils.Warnf("[customAssetHandler] Service unavailable: app is nil")
				http.Error(rw, "notes directory unavailable", http.StatusServiceUnavailable)
				return
			}
			notesDir := a.GetNotesDir()
			if notesDir == "" {
				utils.Warnf("[customAssetHandler] Service unavailable: notes dir empty")
				http.Error(rw, "notes directory unavailable", http.StatusServiceUnavailable)
				return
			}

			if req.Method != http.MethodGet {
				utils.Warnf("[customAssetHandler] Rejected method: %s", req.Method)
				rw.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			prefix := "/notes/"
			if strings.HasPrefix(req.URL.Path, "/note-assets/") {
				prefix = "/note-assets/"
			}

			fs := noDirListingFS{fs: http.Dir(notesDir)}
			http.StripPrefix(prefix, http.FileServer(fs)).ServeHTTP(rw, req)
			return
		}

		next.ServeHTTP(rw, req)
	})
}

type noDirListingFS struct {
	fs http.FileSystem
}

func (nfs noDirListingFS) Open(name string) (http.File, error) {
	file, err := nfs.fs.Open(name)
	if err != nil {
		return nil, err
	}
	stat, err := file.Stat()
	if err != nil {
		_ = file.Close() // read-only file handle being aborted
		return nil, err
	}
	if stat.IsDir() {
		_ = file.Close() // prevent directory listing
		return nil, os.ErrPermission
	}
	return file, nil
}

