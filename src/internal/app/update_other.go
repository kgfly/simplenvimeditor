//go:build !linux && !darwin && !windows

package editorapp

import "fmt"

func platformUpdateKind() (updateKind, error) {
	return updateKind{}, fmt.Errorf("automatic updates are not supported on this OS")
}

func installUpdate(_ *App, _ updateKind, _, _, _ string) error {
	return fmt.Errorf("automatic updates are not supported on this OS")
}
