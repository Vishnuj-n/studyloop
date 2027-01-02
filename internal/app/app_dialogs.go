package app

import "ai-tutor/internal/filepicker"

var errApplicationNotInitialized = filepicker.ErrApplicationNotInitialized

type fileDialogFilter = filepicker.Filter

type openFileDialogOptions = filepicker.Options

// isDialogCancelled reports whether a Wails v3 native file dialog error
// represents the user dismissing the dialog (Cancel / Escape / Close).
func isDialogCancelled(err error) bool {
	return filepicker.IsDialogCancelled(err)
}

// pickSinglePath opens a Wails v3 native single-selection file or folder dialog.
func pickSinglePath(opts openFileDialogOptions) (path string, cancelled bool, err error) {
	return filepicker.PickSinglePath(opts)
}
