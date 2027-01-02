package filepicker

import (
	"errors"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ErrApplicationNotInitialized is returned when the Wails application instance is not ready.
var ErrApplicationNotInitialized = errors.New("application not initialized")

// Filter restricts the files shown in a native OS file dialog.
type Filter struct {
	DisplayName string
	Pattern     string
}

// Options configures a single-selection native OS file or folder dialog.
type Options struct {
	Title                string
	Filters              []Filter
	CanChooseFiles       *bool
	CanChooseDirectories bool
}

// IsDialogCancelled reports whether a Wails v3 native file dialog error
// represents the user dismissing the dialog (Cancel / Escape / Close).
func IsDialogCancelled(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cancelled by user") || strings.Contains(msg, "canceled by user")
}

// PickSinglePath opens a Wails v3 native single-selection file or folder dialog.
// Returns cancelled=true when the user dismisses the dialog or selects an empty path.
// Returns ErrApplicationNotInitialized if application.Get() is nil.
func PickSinglePath(opts Options) (path string, cancelled bool, err error) {
	wailsApp := application.Get()
	if wailsApp == nil {
		return "", false, ErrApplicationNotInitialized
	}

	dlg := wailsApp.Dialog.OpenFile()
	if opts.Title != "" {
		dlg.SetTitle(opts.Title)
	}
	for _, f := range opts.Filters {
		dlg.AddFilter(f.DisplayName, f.Pattern)
	}
	if opts.CanChooseFiles != nil {
		dlg.CanChooseFiles(*opts.CanChooseFiles)
	}
	if opts.CanChooseDirectories {
		dlg.CanChooseDirectories(true)
	}

	selectedPath, err := dlg.PromptForSingleSelection()
	if err != nil {
		if IsDialogCancelled(err) {
			return "", true, nil
		}
		return "", false, err
	}

	selectedPath = strings.TrimSpace(selectedPath)
	if selectedPath == "" {
		return "", true, nil
	}
	return selectedPath, false, nil
}
