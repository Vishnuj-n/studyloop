package main

import (
	"embed"
	"fmt"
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
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

type wailsLogger struct{}

func (l *wailsLogger) Print(message string)   { utils.Infof("[WAILS] %s", message) }
func (l *wailsLogger) Trace(message string)   { utils.Debugf("[WAILS:TRACE] %s", message) }
func (l *wailsLogger) Debug(message string)   { utils.Debugf("[WAILS:DEBUG] %s", message) }
func (l *wailsLogger) Info(message string)    { utils.Infof("[WAILS] %s", message) }
func (l *wailsLogger) Warning(message string) { utils.Warnf("[WAILS] %s", message) }
func (l *wailsLogger) Error(message string)   { utils.Errorf("[WAILS] %s", message) }
func (l *wailsLogger) Fatal(message string)   { utils.Errorf("[WAILS:FATAL] %s", message) }

var _ logger.Logger = (*wailsLogger)(nil)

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

	// Create an instance of the app structure
	a := app.NewApp()

	lockID := "8f4e2a1b-9c3d-4e5f-b6a7-1c2d3e4f5a6b"
	var winOpts *windows.Options
	enableSmartScreen := false
	if os.Getenv("APP_ENV") == "dev" {
		lockID = "studyloop-dev-instance-lock"
		if dataDir := os.Getenv("STUDYLOOP_WEBVIEW_DATA_DIR"); dataDir != "" {
			winOpts = &windows.Options{
				WebviewUserDataPath: dataDir,
			}
			// Keep AdditionalBrowserArgs empty so WebView2 honors WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS (e.g., CDP).
			enableSmartScreen = true
		}
	}

	// Create application with options
	err := wails.Run(&options.App{
		Title:                            "Studyloop",
		Width:                            1024,
		Height:                           768,
		WindowStartState:                 options.Maximised,
		Logger:                           &wailsLogger{},
		Windows:                          winOpts,
		EnableFraudulentWebsiteDetection: enableSmartScreen,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: lockID,
			OnSecondInstanceLaunch: func(secondInstanceData options.SecondInstanceData) {
				// ponytail: focus existing window if user opens executable again
				if ctx := a.GetCtx(); ctx != nil {
					wailsruntime.WindowUnminimise(ctx)
					wailsruntime.Show(ctx)
				}
			},
		},
		AssetServer: &assetserver.Options{
			Assets:  assets,
			Handler: customAssetHandler(a),
		},
		BackgroundColour: &options.RGBA{R: 249, G: 249, B: 251, A: 255},
		OnStartup:        a.Startup,
		OnShutdown:       a.Shutdown,
		Debug: options.Debug{
			OpenInspectorOnStartup: true,
		},
		Bind: []interface{}{
			a,
		},
	})

	if err != nil {
		utils.Errorf("wails.Run failed: %v", err)
		println("Error:", err.Error())
	}
}

func customAssetHandler(a *app.App) http.Handler {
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

