package wevtapi

import "errors"

// Ошибка недоступности wevtapi для систем, отличных от Windows
var ErrUnsupported = errors.New("wevtapi is only available on Windows")

// Минимальный набор полей канала для списка
type Channel struct {
	Name        string
	RecordCount uint64
}

// Минимальный набор полей события для вывода
type Event struct {
	SystemTime string
	Level      int
	LevelName  string
	EventID    int
	Message    string
	Data       []string
}
