//go:build !windows

package clipboard

import "errors"

func copyNative(string) error {
	return errors.New("Native clipboard is only implemented on Windows")
}
