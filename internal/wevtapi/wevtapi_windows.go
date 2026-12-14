//go:build windows

package wevtapi

import (
	"encoding/xml"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// Указатели на функции wevtapi.dll для вызова через syscall
var (
	wevtapiDLL                   = syscall.NewLazyDLL("wevtapi.dll")
	procEvtOpenChannelEnum       = wevtapiDLL.NewProc("EvtOpenChannelEnum")
	procEvtNextChannelPath       = wevtapiDLL.NewProc("EvtNextChannelPath")
	procEvtOpenLog               = wevtapiDLL.NewProc("EvtOpenLog")
	procEvtGetLogInfo            = wevtapiDLL.NewProc("EvtGetLogInfo")
	procEvtQuery                 = wevtapiDLL.NewProc("EvtQuery")
	procEvtNext                  = wevtapiDLL.NewProc("EvtNext")
	procEvtRender                = wevtapiDLL.NewProc("EvtRender")
	procEvtOpenPublisherMetadata = wevtapiDLL.NewProc("EvtOpenPublisherMetadata")
	procEvtFormatMessage         = wevtapiDLL.NewProc("EvtFormatMessage")
	procEvtClose                 = wevtapiDLL.NewProc("EvtClose")
)

// Флаги запросов, свойства журналов, типы значений и коды ошибок Windows
const (
	evtOpenChannelPath       = 0x1
	evtQueryChannelPath      = 0x1
	evtQueryReverseDirection = 0x200
	evtLogNumberOfLogRecords = 5
	evtVarTypeUInt64         = 10
	evtRenderEventXml        = 1
	evtFormatMessageEvent    = 1
	evtFormatMessageLevel    = 2
	errorInsufficientBuffer  = syscall.Errno(122)
	errorNoMoreItems         = syscall.Errno(259)
	winEventBatchSize        = 128
)

// Минимальная структура XML события для полей System и EventData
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

// Ключ кэша названия уровня по провайдеру и номеру уровня
type levelKey struct {
	provider string
	level    int
}

// Значение EVT_VARIANT для свойств журнала и каналов
type evtVariant struct {
	Value uint64
	Count uint32
	Type  uint32
}

// Перечисляет каналы и количество записей
func ListChannels() ([]Channel, error) {
	enumHandle, _, enumErr := procEvtOpenChannelEnum.Call(0, 0)
	if enumHandle == 0 {
		return nil, enumErr
	}
	defer closeHandle(enumHandle)

	buffer := make([]uint16, 256)
	channels := make([]Channel, 0, 256)
	for {
		var used uint32
		// Получаем следующее имя канала
		ok, _, callErr := procEvtNextChannelPath.Call(
			enumHandle,
			uintptr(len(buffer)),
			uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(unsafe.Pointer(&used)),
		)
		if ok == 0 {
			if errors.Is(callErr, errorNoMoreItems) {
				break
			}
			if errors.Is(callErr, errorInsufficientBuffer) && used > uint32(len(buffer)) {
				buffer = make([]uint16, used)
				continue
			}
			return nil, callErr
		}
		name := syscall.UTF16ToString(buffer[:used])
		if name == "" {
			continue
		}
		if count, err := channelRecordCount(name); err == nil {
			channels = append(channels, Channel{Name: name, RecordCount: count})
		}
	}
	slices.SortFunc(channels, func(a, b Channel) int {
		if a.RecordCount > b.RecordCount {
			return -1
		}
		if a.RecordCount < b.RecordCount {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return channels, nil
}

// Возвращает количество записей канала
func channelRecordCount(name string) (uint64, error) {
	namePtr, err := utf16Ptr(name)
	if err != nil {
		return 0, err
	}
	logHandle, _, logErr := procEvtOpenLog.Call(0, uintptr(unsafe.Pointer(namePtr)), evtOpenChannelPath)
	runtime.KeepAlive(namePtr)
	if logHandle == 0 {
		return 0, logErr
	}
	defer closeHandle(logHandle)

	var variant evtVariant
	var used uint32
	// Запрашиваем количество записей
	ok, _, callErr := procEvtGetLogInfo.Call(
		logHandle,
		evtLogNumberOfLogRecords,
		unsafe.Sizeof(variant),
		uintptr(unsafe.Pointer(&variant)),
		uintptr(unsafe.Pointer(&used)),
	)
	if ok == 0 {
		return 0, callErr
	}
	if variant.Type != evtVarTypeUInt64 {
		return 0, syscall.EINVAL
	}
	return variant.Value, nil
}

// Собирает XPath с фильтром по уровню и дате события
func buildWinEventQuery(minLevel, maxLevel int, since string) string {
	var timeFilter string
	if since != "" {
		timeFilter = "TimeCreated[@SystemTime >= '" + since + "']"
	}
	var levelFilter string
	if maxLevel > 0 {
		switch {
		case minLevel > 0 && minLevel == maxLevel:
			levelFilter = "Level = " + strconv.Itoa(minLevel)
		case minLevel > 0:
			levelFilter = "Level >= " + strconv.Itoa(minLevel) + " and Level <= " + strconv.Itoa(maxLevel)
		default:
			levelFilter = "Level <= " + strconv.Itoa(maxLevel)
		}
	}
	if timeFilter == "" && levelFilter == "" {
		return "*"
	}
	if timeFilter == "" {
		return "*[System[" + levelFilter + "]]"
	}
	if levelFilter == "" {
		return "*[System[" + timeFilter + "]]"
	}
	return "*[System[" + timeFilter + " and " + levelFilter + "]]"
}

// Читает последние события канала с фильтром по уровню и дате
func ReadChannel(channel string, limit, minLevel, maxLevel int, since string) ([]Event, error) {
	if channel == "" || limit <= 0 {
		return nil, nil
	}
	channelPtr, err := utf16Ptr(channel)
	if err != nil {
		return nil, err
	}
	queryPtr, err := utf16Ptr(buildWinEventQuery(minLevel, maxLevel, since))
	if err != nil {
		return nil, err
	}
	// Открываем набор событий канала по XPath
	queryHandle, _, queryErr := procEvtQuery.Call(
		0,
		uintptr(unsafe.Pointer(channelPtr)),
		uintptr(unsafe.Pointer(queryPtr)),
		evtQueryChannelPath|evtQueryReverseDirection,
	)
	runtime.KeepAlive(channelPtr)
	runtime.KeepAlive(queryPtr)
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
			if errors.Is(nextErr, errorNoMoreItems) || errors.Is(nextErr, syscall.Errno(0)) {
				break
			}
			return nil, nextErr
		}
		if returned == 0 {
			break
		}
		for i := range int(returned) {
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
		if errors.Is(callErr, errorInsufficientBuffer) && used > uint32(len(buffer)) {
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
		// Рендерим текст на системном языке (в зависимости от настройке locale)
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
		if errors.Is(callErr, errorInsufficientBuffer) && used > uint32(len(buffer)) {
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
	handle, _, _ := procEvtOpenPublisherMetadata.Call(0, uintptr(unsafe.Pointer(providerPtr)), 0, 0, 0)
	runtime.KeepAlive(providerPtr)
	return handle
}

// Преобразует строку в UTF-16 указатель
func utf16Ptr(value string) (*uint16, error) {
	return syscall.UTF16PtrFromString(value)
}

// Закрывает handle wevtapi
func closeHandle(handle uintptr) {
	if handle != 0 {
		// Освобождаем handle
		_, _, _ = procEvtClose.Call(handle)
	}
}
