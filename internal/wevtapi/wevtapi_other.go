//go:build !windows

package wevtapi

// Заглушка для систем, отличных от Windows

func ListChannels() ([]Channel, error) {
	return nil, ErrUnsupported
}

func ReadChannel(string, int, int, int) ([]Event, error) {
	return nil, ErrUnsupported
}
