//go:build !windows

package wevtapi

// Заглушка для систем, отличных от Windows
func ReadChannel(string, int) ([]Event, error) {
	return nil, ErrUnsupported
}
