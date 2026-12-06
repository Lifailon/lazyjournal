//go:build windows

package wevtapi

import (
	"encoding/xml"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

// Процедуры wevtapi.dll
var (
	wevtapiDLL                   = syscall.NewLazyDLL("wevtapi.dll")
	procEvtQuery                 = wevtapiDLL.NewProc("EvtQuery")
	procEvtNext                  = wevtapiDLL.NewProc("EvtNext")
	procEvtRender                = wevtapiDLL.NewProc("EvtRender")
	procEvtOpenPublisherMetadata = wevtapiDLL.NewProc("EvtOpenPublisherMetadata")
	procEvtFormatMessage         = wevtapiDLL.NewProc("EvtFormatMessage")
	procEvtClose                 = wevtapiDLL.NewProc("EvtClose")
)

// Константы wevtapi и коды ошибок
const (
	evtQueryChannelPath      = 0x1
	evtQueryReverseDirection = 0x200
	evtRenderEventXml        = 1
	evtFormatMessageEvent    = 1
	evtFormatMessageLevel    = 2
	errorInsufficientBuffer  = syscall.Errno(122)
	errorNoMoreItems         = syscall.Errno(259)
	winEventQuery            = "*[System[TimeCreated[timediff(@SystemTime) <= 2592000000]]]"
	winEventBatchSize        = 128
)

type eventXML struct {
	System struct {
		Provider struct {
			Name string `xml:"Name,attr"`
		} `xml:"Provider"`
		EventID     int `xml:"EventID"`
		Level       int `xml:"Level"`
		TimeCreated struct {
			SystemTime string `xml:"SystemTime,attr"`
		} `xml:"TimeCreated"`
	} `xml:"System"`
	EventData struct {
		Data []struct {
			Value string `xml:",chardata"`
		} `xml:"Data"`
	} `xml:"EventData"`
}

type levelKey struct {
	provider string
	level    int
}

// Читает последние события канала через нативный wevtapi
func ReadChannel(channel string, limit int) ([]Event, error) {
	if channel == "" || limit <= 0 {
		return nil, nil
	}
	channelPtr, err := utf16Ptr(channel)
	if err != nil {
		return nil, err
	}
	queryPtr, err := utf16Ptr(winEventQuery)
	if err != nil {
		return nil, err
	}
	// Открываем набор событий канала по XPath
	queryHandle, _, queryErr := procEvtQuery.Call(0, channelPtr, queryPtr, evtQueryChannelPath|evtQueryReverseDirection)
	if queryHandle == 0 {
		return nil, queryErr
	}
	defer closeHandle(queryHandle)

	eventHandles := make([]uintptr, winEventBatchSize)
	publishers := make(map[string]uintptr)
	levels := make(map[levelKey]string)
	defer func() {
		for _, handle := range publishers {
			closeHandle(handle)
		}
	}()

	events := make([]Event, 0, limit)
	for len(events) < limit {
		batch := len(eventHandles)
		if remaining := limit - len(events); remaining < batch {
			batch = remaining
		}
		var returned uint32
		// Забираем следующую порцию событий
		ok, _, nextErr := procEvtNext.Call(
			queryHandle,
			uintptr(batch),
			uintptr(unsafe.Pointer(&eventHandles[0])),
			0,
			0,
			uintptr(unsafe.Pointer(&returned)),
		)
		if ok == 0 {
			if nextErr == errorNoMoreItems || nextErr == syscall.Errno(0) {
				break
			}
			return nil, nextErr
		}
		if returned == 0 {
			break
		}
		for i := 0; i < int(returned); i++ {
			eventHandle := eventHandles[i]
			event, eventErr := readEvent(eventHandle, publishers, levels)
			closeHandle(eventHandle)
			if eventErr == nil {
				events = append(events, event)
			}
		}
	}
	// Возвращаем хронологический порядок
	slices.Reverse(events)
	return events, nil
}

// Рендерит XML события и локализованные поля
func readEvent(eventHandle uintptr, publishers map[string]uintptr, levels map[levelKey]string) (Event, error) {
	xmlData, err := renderEvent(eventHandle)
	if err != nil {
		return Event{}, err
	}
	var raw eventXML
	if err := xml.Unmarshal(xmlData, &raw); err != nil {
		return Event{}, err
	}
	event := Event{
		SystemTime: raw.System.TimeCreated.SystemTime,
		Level:      raw.System.Level,
		EventID:    raw.System.EventID,
	}
	for _, data := range raw.EventData.Data {
		if value := strings.TrimSpace(data.Value); value != "" {
			event.Data = append(event.Data, value)
		}
	}
	provider := raw.System.Provider.Name
	if provider == "" {
		return event, nil
	}
	publisher, ok := publishers[provider]
	if !ok {
		publisher = openPublisher(provider)
		publishers[provider] = publisher
	}
	if publisher == 0 {
		return event, nil
	}
	event.Message = formatMessage(publisher, eventHandle, evtFormatMessageEvent)
	key := levelKey{provider: provider, level: raw.System.Level}
	if levelName, ok := levels[key]; ok {
		event.LevelName = levelName
	} else {
		event.LevelName = formatMessage(publisher, eventHandle, evtFormatMessageLevel)
		levels[key] = event.LevelName
	}
	return event, nil
}

// Получает XML события в UTF-16
func renderEvent(eventHandle uintptr) ([]byte, error) {
	buffer := make([]byte, 64*1024)
	for {
		var used, propertyCount uint32
		// Рендерим событие в XML
		ok, _, callErr := procEvtRender.Call(
			0,
			eventHandle,
			evtRenderEventXml,
			uintptr(len(buffer)),
			uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(unsafe.Pointer(&used)),
			uintptr(unsafe.Pointer(&propertyCount)),
		)
		if ok != 0 {
			if used > uint32(len(buffer)) {
				used = uint32(len(buffer))
			}
			if used < 2 {
				return nil, syscall.EINVAL
			}
			value := unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[0])), int(used)/2)
			return []byte(syscall.UTF16ToString(value)), nil
		}
		if callErr == errorInsufficientBuffer && used > uint32(len(buffer)) {
			buffer = make([]byte, used)
			continue
		}
		return nil, callErr
	}
}

// Рендерит сообщение или уровень события
func formatMessage(publisher, eventHandle uintptr, flag uint32) string {
	buffer := make([]uint16, 4096)
	for {
		var used uint32
		// Рендерим текст на системном языке
		ok, _, callErr := procEvtFormatMessage.Call(
			publisher,
			eventHandle,
			0,
			0,
			0,
			uintptr(flag),
			uintptr(len(buffer)),
			uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(unsafe.Pointer(&used)),
		)
		if ok != 0 {
			if used > uint32(len(buffer)) {
				used = uint32(len(buffer))
			}
			return strings.TrimSpace(syscall.UTF16ToString(buffer[:used]))
		}
		if callErr == errorInsufficientBuffer && used > uint32(len(buffer)) {
			buffer = make([]uint16, used)
			continue
		}
		return ""
	}
}

// Открывает metadata провайдера для рендера сообщений
func openPublisher(provider string) uintptr {
	providerPtr, err := utf16Ptr(provider)
	if err != nil {
		return 0
	}
	// Загружаем metadata по имени провайдера
	handle, _, _ := procEvtOpenPublisherMetadata.Call(0, providerPtr, 0, 0, 0)
	return handle
}

// Преобразует строку в UTF-16 указатель
func utf16Ptr(value string) (uintptr, error) {
	ptr, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return 0, err
	}
	return uintptr(unsafe.Pointer(ptr)), nil
}

// Закрывает handle wevtapi
func closeHandle(handle uintptr) {
	if handle != 0 {
		// Освобождаем handle
		_, _, _ = procEvtClose.Call(handle)
	}
}
