package app

import (
	"errors"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var errApplicationNotInitialized = errors.New("application not initialized")

type fileDialogFilter struct {
	displayName string
	pattern     string
}

type openFileDialogOptions struct {
	title                string
	filters              []fileDialogFilter
	canChooseFiles       *bool
	canChooseDirectories bool
}

// isDialogCancelled reports whether a Wails v3 native file dialog error
// represents the user dismissing the dialog (Cancel / Escape / Close).
func isDialogCancelled(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cancelled by user") || strings.Contains(msg, "canceled by user")
}

// pickSinglePath opens a Wails v3 native single-selection file or folder dialog.
// Returns cancelled=true when the user dismisses the dialog or selects an empty path.
// Returns errApplicationNotInitialized if application.Get() is nil.
func pickSinglePath(opts openFileDialogOptions) (path string, cancelled bool, err error) {
	wailsApp := application.Get()
	if wailsApp == nil {
		return "", false, errApplicationNotInitialized
	}

	dlg := wailsApp.Dialog.OpenFile()
	if opts.title != "" {
		dlg.SetTitle(opts.title)
	}
	for _, f := range opts.filters {
		dlg.AddFilter(f.displayName, f.pattern)
	}
	if opts.canChooseFiles != nil {
		dlg.CanChooseFiles(*opts.canChooseFiles)
	}
	if opts.canChooseDirectories {
		dlg.CanChooseDirectories(true)
	}

	selectedPath, err := dlg.PromptForSingleSelection()
	if err != nil {
		if isDialogCancelled(err) {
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
