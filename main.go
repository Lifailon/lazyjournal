package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/awesome-gocui/gocui"
	"golang.org/x/text/encoding/charmap"
	winUnicode "golang.org/x/text/encoding/unicode"
	"gopkg.in/yaml.v3"

	"github.com/Lifailon/lazyjournal/internal/iouring"
	"github.com/Lifailon/lazyjournal/internal/wevtapi"
)

var appVersion string = "0.8.9"

// Структура конфигурации
type Config struct {
	Settings  Settings  `yaml:"settings"`
	Hotkeys   Hotkeys   `yaml:"hotkeys"`
	Interface Interface `yaml:"interface"`
	Ssh       Ssh       `yaml:"ssh"`
}

// Структура доступных параметров для переопределения значений по умолчанию при запуске (#27)
type Settings struct {
	LoggingEnable       string `yaml:"loggingEnable"`
	LoggingPath         string `yaml:"loggingPath"`
	LoggingType         string `yaml:"loggingType"`
	TailModeDisable     string `yaml:"tailModeDisable"`
	TailModeLines       string `yaml:"tailModeLines"`
	UpdateInterval      string `yaml:"updateInterval"`
	IgnoreCaseFilter    string `yaml:"ignoreCaseFilter"`
	MinSymbolFilter     string `yaml:"minSymbolFilter"`
	DelayFilter         string `yaml:"delayFilter"`
	TimezoneFilter      string `yaml:"timezoneFilter"`
	MouseDisable        string `yaml:"mouseDisable"`
	WrapModeDisable     string `yaml:"wrapModeDisable"`
	DockerStreamOnly    string `yaml:"dockerStreamOnly"`
	DockerContext       string `yaml:"dockerContext"`
	PodmanContext       string `yaml:"podmanContext"`
	KubernetesContext   string `yaml:"kubernetesContext"`
	KubernetesNamespace string `yaml:"kubernetesNamespace"`
	UnitType            string `yaml:"unitType"`
	JournalField        string `yaml:"journalField"`
	JournalPriority     string `yaml:"journalPriority"`
	JournalBootPeriod   string `yaml:"journalBootPeriod"`
	CustomPath          string `yaml:"customPath"`
	ColorModeDisable    string `yaml:"colorModeDisable"`
	ColorActionsDisable string `yaml:"colorActionsDisable"`
}

// StyleAttributes поддерживает в YAML как одиночную строку ("green"), так и список атрибутов ([green, bold])
type StyleAttributes []string

func (s *StyleAttributes) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		var single string
		if err := value.Decode(&single); err != nil {
			return err
		}
		if single == "" {
			*s = nil
			return nil
		}
		*s = StyleAttributes{single}
		return nil
	}
	var list []string
	if err := value.Decode(&list); err != nil {
		return err
	}
	*s = StyleAttributes(list)
	return nil
}

func (s StyleAttributes) String() string {
	return strings.Join(s, ", ")
}

// Структура доступных параметров для настройки интерфейса (#37)
type Interface struct {
	SystemLogList           string          `yaml:"systemLogList"`
	FileLogList             string          `yaml:"fileLogList"`
	ContainerLogList        string          `yaml:"containerLogList"`
	SinceDateFilterMode     string          `yaml:"sinceDateFilterMode"`
	UntilDateFilterMode     string          `yaml:"untilDateFilterMode"`
	ForegroundColor         string          `yaml:"foregroundColor"`
	BackgroundColor         string          `yaml:"backgroundColor"`
	SelectedForegroundColor string          `yaml:"selectedForegroundColor"`
	SelectedBackgroundColor string          `yaml:"selectedBackgroundColor"`
	FrameColor              string          `yaml:"frameColor"`
	TitleColor              string          `yaml:"titleColor"`
	SelectedFrameColor      string          `yaml:"selectedFrameColor"`
	SelectedTitleColor      StyleAttributes `yaml:"selectedTitleColor"`
	ErrorColor              string          `yaml:"errorColor"`
}

// Структура доступных сочетаний клавиш для переопределения (#23)
type Hotkeys struct {
	ShowHelp               string `yaml:"showHelp"`
	ShowManager            string `yaml:"showManager"`
	SwitchWindow           string `yaml:"switchWindow"`
	BackSwitchWindows      string `yaml:"backSwitchWindows"`
	Up                     string `yaml:"up"`
	QuickUp                string `yaml:"quickUp"`
	VeryQuickUp            string `yaml:"veryQuickUp"`
	SwitchFilterMode       string `yaml:"switchFilterMode"`
	Down                   string `yaml:"down"`
	QuickDown              string `yaml:"quickDown"`
	VeryQuickDown          string `yaml:"veryQuickDown"`
	BackSwitchFilterMode   string `yaml:"backSwitchFilterMode"`
	Left                   string `yaml:"left"`
	Right                  string `yaml:"right"`
	DisableFilterByDate    string `yaml:"disableFilterByDate"`
	LoadJournal            string `yaml:"loadJournal"`
	GoToFilter             string `yaml:"goToFilter"`
	GoToEnd                string `yaml:"goToEnd"`
	GoToTop                string `yaml:"goToTop"`
	TailModeMore           string `yaml:"tailModeMore"`
	TailModeLess           string `yaml:"tailModeLess"`
	UpdateIntervalMore     string `yaml:"updateIntervalMore"`
	UpdateIntervalLess     string `yaml:"updateIntervalLess"`
	AutoUpdateJournal      string `yaml:"autoUpdateJournal"`
	UpdateJournal          string `yaml:"updateJournal"`
	UpdateLists            string `yaml:"updateLists"`
	SwitchIgnoreCaseFilter string `yaml:"switchIgnoreCaseFilter"`
	SwitchColorMode        string `yaml:"switchColorMode"`
	SwitchPriority         string `yaml:"switchPriority"`
	SwitchSystemBootPeriod string `yaml:"switchSystemBootPeriod"`
	SwitchDockerMode       string `yaml:"switchDockerMode"`
	SwitchStreamMode       string `yaml:"switchStreamMode"`
	SwitchKubePreviousPods string `yaml:"switchKubePreviousPods"`
	TimestampShow          string `yaml:"timestampShow"`
	CopyToClipboard        string `yaml:"copyToClipboard"`
	Exit                   string `yaml:"exit"`
}

// Структура с содержимым массива ssh хостов с параметрами подключения
type Ssh struct {
	Hosts []string `yaml:"hosts"`
}

// Структура хранения информации о журналах
type Journal struct {
	name    string // название журнала (имя службы) или дата загрузки
	boot_id string // id загрузки системы
}

type Logfile struct {
	name string
	path string
}

type DockerContainers struct {
	name      string
	rawName   string
	id        string
	namespace string
}

// Структура для парсинга логов из docker cli
type dockerLogLines struct {
	isError   bool
	timestamp time.Time
	content   string
}

// Основная структура приложения (графический интерфейс и данные журналов)
type App struct {
	gui *gocui.Gui // графический интерфейс (gocui)

	foregroundColor         gocui.Attribute // цвет текста по умолчанию
	backgroundColor         gocui.Attribute // цвет фона интерфейса
	selectedForegroundColor gocui.Attribute // Цвет текста при выборе в списке
	selectedBackgroundColor gocui.Attribute // Цвет фона при выборе в списке
	frameColor              gocui.Attribute // цвет окон
	titleColor              gocui.Attribute // цвет заголовка окон
	selectedFrameColor      gocui.Attribute // цвет выбранного окна
	selectedTitleColor      gocui.Attribute // цвет заголовка выбранного окна
	errorColor              gocui.Attribute // цвет ошибок

	// Цвета окон по умолчанию (изменяется в зависимости от доступности журналов)
	journalListFrameColor gocui.Attribute
	fileSystemFrameColor  gocui.Attribute
	dockerFrameColor      gocui.Attribute

	sshMode                bool     // использовать вызов команд (exec.Command) через ssh
	sshStatus              string   // режим работы (false или имя хоста) для статуса
	sshOptions             []string // опции для ssh подключения
	testMode               bool     // исключаем вызовы к gocui при тестирование функций
	colorModeDisable       bool     // отключить покраску логов
	colorActionsDisable    bool     // отключить покраску для действий (blue color)
	mouseSupport           bool     // включение/отключение поддержки мыши
	wrapSupport            bool     // включение/отключение встроенного переноса строк в окне содержимого логов
	dockerStreamLogs       bool     // принудительное чтение журналов контейнеров Docker из потоков (по умолчанию, чтение происходит из файловой системы, если есть доступ)
	dockerStreamLogsStatus string   // отображаемый режим чтения журнала Docker в статусе (в зависимости от прав доступа и флага)
	dockerStreamMode       string   // переменная для хранения режима чтения потоков (stream, stdout или stderr)

	dockerContext             string
	podmanContext             string
	kubernetesContext         string
	kubernetesNamespace       string
	kubernetesNamespaceStatus string
	kubernetesPreviousPods    string

	getOS         string   // название ОС
	getArch       string   // архитектура процессора
	hostName      string   // текущее имя хоста для покраски в логах
	userName      string   // текущее имя пользователя
	systemDisk    string   // порядковая буква системного диска для Windows
	userNameArray []string // список всех пользователей
	userNameSet   map[string]struct{}
	wordRegexes   sync.Map // cached *regexp.Regexp values used by concurrent coloring

	unitType              string // фильтрация списков системных и пользовательских юнитов по типу (#46)
	journalField          string // фильтрация списка системных журналов по полю
	journalPriority       string // фильтрация вывода журналов journald (системных и пользовательских) и событий Windows по приоритету
	journalBootPeriod     string // фильтрация вывода системных и пользовательских журналов по порядковому номеру загрузки системы
	journalBootInitial    string // значение периода загрузки системы, переданное через флаг или конфигурацию
	journalBootInitialSet bool   // признак наличия 4-го состояния периода загрузки системы
	customPath            string // пользовательский путь для поиска логов в файловой системе (#31)

	selectUnits                  string // название журнала (systemUnits/userUnits/systemJournals/kernelBoot/auditd)
	selectPath                   string // путь к логам (varlog/customPath/descriptor)
	selectContainerizationSystem string // название системы контейнеризации (docker/compose/podman/kubernetes)
	selectFilterMode             string // режим фильтрации (exact/fuzzy/regex/timestamp)

	logViewCount     string   // количество логов для просмотра
	logUpdateSeconds int      // период фонового обновления журнала
	secondsChan      chan int // канал для изменения интервала обновления в горутине

	logLoadMutex  sync.Mutex // последовательная загрузка журналов в горутинах
	logStateMutex sync.Mutex // защита состояния вывода журнала при асинхронной загрузке
	logStarted    time.Time
	logsTitle     string

	journals           []Journal // список (массив/срез) журналов для отображения
	maxVisibleServices int       // максимальное количество видимых элементов в окне списка служб
	startServices      int       // индекс первого видимого элемента
	selectedJournal    int       // индекс выбранного журнала

	logfiles        []Logfile
	maxVisibleFiles int
	startFiles      int
	selectedFile    int

	dockerContainers           []DockerContainers
	maxVisibleDockerContainers int
	startDockerContainers      int
	selectedDockerContainer    int

	// Фильтрация по дате
	timestampFilterView bool      // отображение окон
	sinceDateFilterMode bool      // использовать режим фильтрации для since
	untilDateFilterMode bool      // использовать режим фильтрации для until
	sinceFilterText     string    // начало отрезка времени
	sinceFilterDate     time.Time // начало отрезка времени в формате time для проверки
	untilFilterText     string    // конец отрезка времени
	untilFilterDate     time.Time // конец отрезка времени в формате time для проверки
	limitFilterDate     time.Time // предельное значение для проверки untilFilterDate
	filterByDateStatus  string    // текстовое значение режима работы фильтра по дате для статуса
	filterByBootStatus  string    // текстовое значение режима работы фильтра по номеру загрузки системы для статуса
	timezoneFilter      string    // смещение UTC для фильтрации по дате

	// Текст для фильтрации список журналов
	filterListText string

	// Массивы для хранения списка журналов без фильтрации
	journalsNotFilter         []Journal
	logfilesNotFilter         []Logfile
	dockerContainersNotFilter []DockerContainers

	// Переменные для отслеживания изменений размера окна
	windowWidth  int
	windowHeight int

	ignoreCaseFilter    bool          // включить режим игнорирования регистра при фильтрации вывода логов по умолчанию
	minSymbolFilter     int           // минимальное кол-во символов дли фильтрации вывода
	filterDebounce      time.Duration // задержка применения фильтра при вводе текста (дебаунс в мс)
	filterDebounceTimer *time.Timer   // таймер дебаунса фильтра вывода логов
	filterText          string        // текст для фильтрации вывода логов
	currentLogLines     []string      // набор строк (срез) для хранения вывода логов без фильтрации
	filteredLogLines    []string      // набор строк (срез) для хранения вывода логов после фильтрации и до покраски
	coloredLogLines     []string      // набор строк (срез) для хранения вывода логов после фильтрации и покраски
	logColored          []bool        // маска покраски (true, если строка уже окрашена)
	lazyColor           bool          // использовать покраску только видимого окна
	logScrollPos        int           // позиция прокрутки для отображаемых строк журнала
	lastFilterText      string        // фиксируем содержимое последнего ввода текста для фильтрации
	lastFilterMode      string        // фиксируем последний режим фильтрации (для пересчёта при смене режима)
	logsViewHeight      int           // количество видимых строк, которые умещается в окно отображения логов (для копирования в буфер обмена)

	// Настройка логирования приложения
	logging     bool
	loggingFile *os.File
	loggingPath string
	loggingType string

	autoScroll        bool   // используется для автоматического скроллинга вниз при обновлении (если это не ручной скроллинг)
	disableAutoScroll bool   // отключение автоматического обновления вывода
	lastUpdateLine    string // фиксируем предпоследнюю строку для делимитра
	updateTime        string // фиксируем время загрузки журнала для делимитра

	lastDateUpdateFile time.Time // последняя дата изменения файла
	lastSizeFile       int64     // размер файла
	updateFile         bool      // проверка для обновления вывода в горутине (отключение только если нет изменений в файле и для Windows Event)

	lastWindow   string // фиксируем последний используемый источник для вывода логов
	lastSelected string // фиксируем название последнего выбранного журнала или контейнера

	// Переменные для хранения значений автообновления вывода при смене окна
	lastSelectUnits            string
	lastBootId                 string
	lastLogPath                string
	lastContainerizationSystem string
	lastContainerId            string

	// Фиксируем последнее время загрузки журнала
	debugStartTime time.Time
	debugLoadTime  string
	// Фиксируем последнее время покраски журнала
	debugColorTime string

	// Отключение привязки горячих клавиш на время загрузки списка
	keybindingsEnabled bool

	// Отключение отображения встроенных временных меток (timestamp) для логов контейнеров Docker и Kubernetes
	timestampDocker bool
	// Отключение отображения типа потока (stdout/stderr) для логов Docker
	streamTypeDocker bool

	// Регулярные выражения для покраски строк
	trimHttpRegex      *regexp.Regexp
	trimHttpsRegex     *regexp.Regexp
	hexByteRegex       *regexp.Regexp
	dateTimeRegex      *regexp.Regexp
	integersInputRegex *regexp.Regexp
	syslogUnitRegex    *regexp.Regexp

	lastCurrentView   string // фиксируем последнее используемое окно для Esc после /
	backCurrentView   bool   // отключаем/ключаем возврат
	globalCurrentView string // хранение названия текущего окна после возврата из окна менеджера

	dockerCompose        string            // название используемого исполняемого файла docker-compose или как плагин "docker compose"
	uniquePrefixColorMap map[string]string // карта для хранения уникального цвета для каждого контейнера в стеках compose
}

// Описание флагов
var (
	helpDescription              = "Show help"
	versionDescription           = "Show version"
	configDescription            = "Show configuration of hotkeys and settings (check values)"
	auditDescription             = "Show audit information"
	loggingDescription           = "Enable logging of executed commands for debugging"
	tailModeDisableDescription   = "Disable streaming of new events (log is loaded once without update)"
	tailLinesDescription         = "Change the number of log lines to output (range: 200-200000, default: 10K)"
	updateIntervalDescription    = "Change the update interval of the log output (range: 2-10, default: 5)"
	ignoreCaseFilterDescription  = "Ignore case when filtering"
	minSymbolsFilterDescription  = "Minimum number of symbols for filtering output (range: 1-10, default: 3)"
	delayFilterDescription       = "Debounce delay before filtering during text input (range: 100–2000, default value: 500)"
	timezoneFilterDescription    = "UTC offset when filtering by date (default: +00:00)"
	mouseDisableDescription      = "Disable mouse control support"
	wrapDisableDescription       = "Disable wrap mode in log content"
	dockerStreamOnlyDescription  = "Force reading of Docker container logs in stream mode (by default from the file system)"
	dockerContextDescription     = "Use the specified Docker context (default: default)"
	podmanContextDescription     = "Use the specified Podman context (not used by default)"
	kubernetesContextDescription = "Use the specified Kubernetes context (default: default)"
	namespaceDescription         = "Use the specified Kubernetes namespace (default: all)"
	unitTypeDescription          = "Filter the list of user and system units by type, e.g. \"service,timer,scope,socket,mount\" (default: service)"
	journalFieldDescription      = "Filter the list of system journals by field, e.g. _UID/_PID/_COMM/_EXE/_CMDLINE (default: SYSLOG_IDENTIFIER)"
	journalPriorityDescription   = "Filter the journald logs by priority and Windows Events by level."
	journalBootDescription       = "Filter the journald logs by system boot period, e.g. 0 current or -1 previous (default: all)"
	pathDescription              = "Custom the file system path for searching logs (the current user's home directory is used by default)"
	colorDisableDescription      = "Disable log highlighting (ANSI coloring)"
	commandColorDescription      = "Log highlighting (ANSI coloring) in command-line mode"
	commandExactDescription      = "Filtering using exact match in command-line mode"
	commandFuzzyDescription      = "Filtering using fuzzy search in command-line mode"
	commandRegexDescription      = "Filtering using regular expression (regexp) in command-line mode"
	sshDescription               = "Connect to a remote host using standard ssh options (e.g. lazyjournal --ssh \"root@192.168.3.100 -p 22\")"
)

// Help flag (-h/--help)
func showHelp() {
	fmt.Println("lazyjournal - TUI for searching and viewing logs from journald, auditd, the file system, Docker and Podman containers,")
	fmt.Println("Compose stacks, and Kubernetes pods. It supports log highlighting and several filtering modes.")
	fmt.Println()
	fmt.Println("If you have problems with the application, please open issue: https://github.com/Lifailon/lazyjournal/issues")
	fmt.Println()
	fmt.Println("  Flags:")
	fmt.Println("    --help, -h                 " + helpDescription)
	fmt.Println("    --version, -v              " + versionDescription)
	fmt.Println("    --config, -g               " + configDescription)
	fmt.Println("    --audit, -a                " + auditDescription)
	fmt.Println("    --logging, -l              " + loggingDescription)
	fmt.Println("    --tail-mode-disable, -d    " + tailModeDisableDescription)
	fmt.Println("    --tail-lines, -t           " + tailLinesDescription)
	fmt.Println("    --update-interval, -u      " + updateIntervalDescription)
	fmt.Println("    --ignore-case-filter, -i   " + ignoreCaseFilterDescription)
	fmt.Println("    --min-symbols-filter, -F   " + minSymbolsFilterDescription)
	fmt.Println("    --delay-filter, -y         " + delayFilterDescription)
	fmt.Println("    --timezone-filter, -T      " + timezoneFilterDescription)
	fmt.Println("    --mouse-disable, -m        " + mouseDisableDescription)
	fmt.Println("    --wrap-disable, -w         " + wrapDisableDescription)
	fmt.Println("    --color-disable, -C        " + colorDisableDescription)
	fmt.Println("    --unit-types, -U           " + unitTypeDescription)
	fmt.Println("    --journal-field, -j        " + journalFieldDescription)
	fmt.Println("    --journal-priority, -J     " + journalPriorityDescription)
	fmt.Println("    --journal-boot, -b         " + journalBootDescription)
	fmt.Println("    --custom-path, -p          " + pathDescription)
	fmt.Println("    --docker-stream-only, -o   " + dockerStreamOnlyDescription)
	fmt.Println("    --docker-context, -D       " + dockerContextDescription)
	fmt.Println("    --podman-context, -P       " + podmanContextDescription)
	fmt.Println("    --kubernetes-context, -K   " + kubernetesContextDescription)
	fmt.Println("    --kubernetes-namespace, -n " + namespaceDescription)
	fmt.Println("    --command-color, -c        " + commandColorDescription)
	fmt.Println("    --command-exact, -e        " + commandExactDescription)
	fmt.Println("    --command-fuzzy, -f        " + commandFuzzyDescription)
	fmt.Println("    --command-regex, -r        " + commandRegexDescription)
	fmt.Println("    --ssh, -s                  " + sshDescription)
	fmt.Println()
}

// Config flag (-g/--config)
func showConfig() {
	// Читаем конфигурацию (извлекаем путь и ошибки)
	configPath, err := config.getConfig()

	fmt.Println("configPath:", configPath)
	fmt.Println("---")

	// Проверяем конфигурацию на ошибки
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	// Выводим содержимое конфигурации
	// fmt.Println(string(configData))
	// Выводим полученные значения из конфигурации (форматированный вывод) с проверкой на пустые значения
	fmt.Println("settings:")
	fmt.Printf("  loggingEnable:            %s\n", config.Settings.LoggingEnable)
	fmt.Printf("  loggingPath:              %s\n", config.Settings.LoggingPath)
	fmt.Printf("  loggingType:              %s\n", config.Settings.LoggingType)
	fmt.Printf("  tailModeDisable:          %s\n", config.Settings.TailModeDisable)
	fmt.Printf("  tailModeLines:            %s\n", config.Settings.TailModeLines)
	fmt.Printf("  updateInterval:           %s\n", config.Settings.UpdateInterval)
	fmt.Printf("  ignoreCaseFilter:         %s\n", config.Settings.IgnoreCaseFilter)
	fmt.Printf("  minSymbolFilter:          %s\n", config.Settings.MinSymbolFilter)
	fmt.Printf("  delayFilter:              %s\n", config.Settings.DelayFilter)
	fmt.Printf("  timezoneFilter:           %s\n", config.Settings.TimezoneFilter)
	fmt.Printf("  mouseDisable:             %s\n", config.Settings.MouseDisable)
	fmt.Printf("  wrapModeDisable:          %s\n", config.Settings.WrapModeDisable)
	fmt.Printf("  colorModeDisable:         %s\n", config.Settings.ColorModeDisable)
	fmt.Printf("  colorActionsDisable:      %s\n", config.Settings.ColorActionsDisable)
	fmt.Printf("  unitType:                 %s\n", config.Settings.UnitType)
	fmt.Printf("  journalField:             %s\n", config.Settings.JournalField)
	fmt.Printf("  journalPriority:          %s\n", config.Settings.JournalPriority)
	fmt.Printf("  journalBootPeriod:        %s\n", config.Settings.JournalBootPeriod)
	fmt.Printf("  customPath:               %s\n", config.Settings.CustomPath)
	fmt.Printf("  dockerStreamOnly:         %s\n", config.Settings.DockerStreamOnly)
	fmt.Printf("  dockerContext:            %s\n", config.Settings.DockerContext)
	fmt.Printf("  podmanContext:            %s\n", config.Settings.PodmanContext)
	fmt.Printf("  kubernetesContext:        %s\n", config.Settings.KubernetesContext)
	fmt.Printf("  kubernetesNamespace:      %s\n", config.Settings.KubernetesNamespace)

	fmt.Println("interface:")
	fmt.Printf("  SystemLogList:            %s\n", config.Interface.SystemLogList)
	fmt.Printf("  FileLogList:              %s\n", config.Interface.FileLogList)
	fmt.Printf("  ContainerLogList:         %s\n", config.Interface.ContainerLogList)
	fmt.Printf("  sinceDateFilterMode:      %s\n", config.Interface.SinceDateFilterMode)
	fmt.Printf("  untilDateFilterMode:      %s\n", config.Interface.UntilDateFilterMode)
	fmt.Printf("  foregroundColor:          %s\n", config.Interface.ForegroundColor)
	fmt.Printf("  backgroundColor:          %s\n", config.Interface.BackgroundColor)
	fmt.Printf("  selectedForegroundColor:  %s\n", config.Interface.SelectedForegroundColor)
	fmt.Printf("  selectedBackgroundColor:  %s\n", config.Interface.SelectedBackgroundColor)
	fmt.Printf("  frameColor:               %s\n", config.Interface.FrameColor)
	fmt.Printf("  titleColor:               %s\n", config.Interface.TitleColor)
	fmt.Printf("  selectedFrameColor:       %s\n", config.Interface.SelectedFrameColor)
	fmt.Printf("  selectedTitleColor:       %s\n", config.Interface.SelectedTitleColor)
	fmt.Printf("  errorColor:               %s\n", config.Interface.ErrorColor)

	fmt.Println("hotkeys:")
	fmt.Printf("  showHelp:                 %s\n", config.Hotkeys.ShowHelp)
	fmt.Printf("  showManager:              %s\n", config.Hotkeys.ShowManager)
	fmt.Printf("  switchWindow:             %s\n", config.Hotkeys.SwitchWindow)
	fmt.Printf("  backSwitchWindows:        %s\n", config.Hotkeys.BackSwitchWindows)
	fmt.Printf("  up:                       %s\n", config.Hotkeys.Up)
	fmt.Printf("  quickUp:                  %s\n", config.Hotkeys.QuickUp)
	fmt.Printf("  veryQuickUp:              %s\n", config.Hotkeys.VeryQuickUp)
	fmt.Printf("  switchFilterMode:         %s\n", config.Hotkeys.SwitchFilterMode)
	fmt.Printf("  down:                     %s\n", config.Hotkeys.Down)
	fmt.Printf("  quickDown:                %s\n", config.Hotkeys.QuickDown)
	fmt.Printf("  veryQuickDown:            %s\n", config.Hotkeys.VeryQuickDown)
	fmt.Printf("  backSwitchFilterMode:     %s\n", config.Hotkeys.BackSwitchFilterMode)
	fmt.Printf("  left:                     %s\n", config.Hotkeys.Left)
	fmt.Printf("  right:                    %s\n", config.Hotkeys.Right)
	fmt.Printf("  disableFilterByDate:      %s\n", config.Hotkeys.DisableFilterByDate)
	fmt.Printf("  loadJournal:              %s\n", config.Hotkeys.LoadJournal)
	fmt.Printf("  goToFilter:               %s\n", config.Hotkeys.GoToFilter)
	fmt.Printf("  goToEnd:                  %s\n", config.Hotkeys.GoToEnd)
	fmt.Printf("  goToTop:                  %s\n", config.Hotkeys.GoToTop)
	fmt.Printf("  tailModeMore:             %s\n", config.Hotkeys.TailModeMore)
	fmt.Printf("  tailModeLess:             %s\n", config.Hotkeys.TailModeLess)
	fmt.Printf("  updateIntervalMore:       %s\n", config.Hotkeys.UpdateIntervalMore)
	fmt.Printf("  updateIntervalLess:       %s\n", config.Hotkeys.UpdateIntervalLess)
	fmt.Printf("  autoUpdateJournal:        %s\n", config.Hotkeys.AutoUpdateJournal)
	fmt.Printf("  updateJournal:            %s\n", config.Hotkeys.UpdateJournal)
	fmt.Printf("  updateLists:              %s\n", config.Hotkeys.UpdateLists)
	fmt.Printf("  switchIgnoreCaseFilter:   %s\n", config.Hotkeys.SwitchIgnoreCaseFilter)
	fmt.Printf("  switchColorMode:          %s\n", config.Hotkeys.SwitchColorMode)
	fmt.Printf("  switchPriority:           %s\n", config.Hotkeys.SwitchPriority)
	fmt.Printf("  switchSystemBootPeriod:   %s\n", config.Hotkeys.SwitchSystemBootPeriod)
	fmt.Printf("  switchDockerMode:         %s\n", config.Hotkeys.SwitchDockerMode)
	fmt.Printf("  switchStreamMode:         %s\n", config.Hotkeys.SwitchStreamMode)
	fmt.Printf("  switchKubePreviousPods:   %s\n", config.Hotkeys.SwitchKubePreviousPods)
	fmt.Printf("  timestampShow:            %s\n", config.Hotkeys.TimestampShow)
	fmt.Printf("  copyToClipboard:          %s\n", config.Hotkeys.CopyToClipboard)
	fmt.Printf("  exit:                     %s\n", config.Hotkeys.Exit)

	if len(config.Ssh.Hosts) >= 1 {
		fmt.Println("ssh:")
		fmt.Printf("  hosts:\n")
		for _, sshHost := range config.Ssh.Hosts {
			fmt.Printf("    - %s\n", sshHost)
		}
	}
}

func homeDir() string {
	homeDir, err := os.UserHomeDir()
	if err == nil && homeDir != "" {
		return homeDir
	}
	switch runtime.GOOS {
	case "windows":
		return "C:\\Users"
	case "darwin":
		return "/Users"
	default:
		return "/home"
	}
}

// Audit (#18)
func (app *App) showAudit() {
	var auditText []string
	app.testMode = true
	app.getOS = runtime.GOOS

	auditText = append(auditText,
		"system:",
		"  date: "+time.Now().Format("02.01.2006 15:04:05"),
		"  go: "+strings.ReplaceAll(runtime.Version(), "go", ""),
	)

	data, err := os.ReadFile("/etc/os-release")
	// Если ошибка при чтении файла, то возвращаем только название ОС
	if err != nil {
		auditText = append(auditText, "  os: "+app.getOS)
	} else {
		var name, version string
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.HasPrefix(line, "NAME=") {
				name = strings.Trim(line[5:], "\"")
			}
			if strings.HasPrefix(line, "VERSION=") {
				version = strings.Trim(line[8:], "\"")
			}
		}
		auditText = append(auditText, "  os: "+app.getOS+" "+name+" "+version)
	}

	auditText = append(auditText, "  arch: "+app.getArch)

	currentUser, _ := user.Current()
	app.userName = currentUser.Username
	if strings.Contains(app.userName, "\\") {
		app.userName = strings.Split(app.userName, "\\")[1]
	}
	auditText = append(auditText, "  username: "+app.userName)

	if app.getOS != "windows" {
		auditText = append(auditText, "  privilege: "+(map[bool]string{true: "root", false: "user"})[os.Geteuid() == 0])
	}

	execPath, err := os.Executable()
	if err == nil {
		if strings.Contains(execPath, "go-build") {
			auditText = append(auditText, "  execType: source code")
		} else {
			auditText = append(auditText, "  execType: binary file")
		}
	}
	auditText = append(auditText, "  execPath: "+execPath)

	if app.getOS == "windows" {
		// Windows Event
		app.loadWinEvents()
		auditText = append(auditText,
			"winEvent:",
			"  logs: ",
			"  - count: "+strconv.Itoa(len(app.journals)),
		)
		// Filesystem
		if app.userName != "runneradmin" {
			app.systemDisk = os.Getenv("SystemDrive")
			if len(app.systemDisk) >= 1 {
				app.systemDisk = string(app.systemDisk[0])
			} else {
				app.systemDisk = "C"
			}
			auditText = append(auditText,
				"fileSystem:",
				"  systemDisk: "+app.systemDisk,
				"  files:",
			)
			paths := []struct {
				fullPath string
				path     string
			}{
				{"Program Files", "ProgramFiles"},
				{"ProgramData", "ProgramData"},
				{"Windows Logs", "WindowsLogs"},
				{"Custom Path", "WinCustomPath"},
			}
			app.customPath = homeDir()
			// Создаем группу для ожидания выполнения всех горутин
			var wg sync.WaitGroup
			// Мьютекс для безопасного доступа к переменной auditText
			var mu sync.Mutex
			for _, path := range paths {
				// Увеличиваем счетчик горутин
				wg.Add(1)
				go func(path struct{ fullPath, path string }) {
					// Отнимаем счетчик горутин при завершении выполнения горутины
					defer wg.Done()
					var fullPath string
					switch {
					case path.fullPath == "Custom Path":
						fullPath = "\"" + strings.ReplaceAll(app.customPath, "\\", "/") + "\""
					case strings.HasPrefix(path.fullPath, "Program"):
						fullPath = "\"" + app.systemDisk + ":/" + path.fullPath + "\""
					case path.fullPath == "Windows Logs":
						fullPath = "\"" + app.systemDisk + ":/Windows/Logs\""
					default:
						fullPath = "\"" + app.systemDisk + ":/Users/" + app.userName + path.fullPath + "\""
					}
					app.loadWinFiles(path.path)
					lenLogFiles := strconv.Itoa(len(app.logfiles))
					// Блокируем доступ на завись в переменную auditText
					mu.Lock()
					auditText = append(auditText,
						"  - path: "+fullPath,
						"    count: "+lenLogFiles,
					)
					// Разблокировать мьютекс
					mu.Unlock()
				}(path)
			}
			// Ожидаем завершения всех горутин
			wg.Wait()
		}
	} else {
		// systemd/journald
		auditText = append(auditText,
			"journald:",
		)
		// default values
		app.unitType = "service"
		app.journalField = "SYSLOG_IDENTIFIER"
		app.journalPriority = "debug"
		app.journalBootPeriod = "all"
		csCheck := app.localCommand(
			"Checking journalctl installation",
			"journalctl", "--version",
		)
		_, err := csCheck.Output()
		if err == nil {
			auditText = append(auditText,
				"  - installed: true",
				"    journals:",
			)
			journalList := []struct {
				name        string
				journalName string
			}{
				{"System units", "systemUnits"},
				{"User units", "userUnits"},
				{"System journals", "systemJournals"},
				{"Kernel boot", "kernelBoot"},
			}
			for _, journal := range journalList {
				app.loadServices(journal.journalName)
				lenJournals := strconv.Itoa(len(app.journals))
				auditText = append(auditText,
					"    - name: "+journal.name,
					"      count: "+lenJournals,
				)
			}
		} else {
			auditText = append(auditText, "  - installed: false")
		}
		// auditd
		auditText = append(auditText,
			"auditd:",
		)
		csCheck = app.localCommand(
			"Checking auditd installation",
			"dpkg-query", "-W", "-f='${Version}'", "auditd",
		)
		auditdVersion, err := csCheck.Output()
		if err == nil {
			auditdVersionString := strings.ReplaceAll(string(auditdVersion), "'", "")
			auditdVersionString = strings.Split(auditdVersionString, "-")[0]
			auditText = append(auditText,
				"  - installed: true",
				"    version: "+string(auditdVersionString),
			)
			if os.Geteuid() == 0 {
				app.loadServices("auditd")
				lenRules := strconv.Itoa(len(app.journals))
				auditText = append(auditText,
					"    rules: "+lenRules,
				)
			} else {
				auditText = append(auditText,
					"    rules: requires root access",
				)
			}
		} else {
			auditText = append(auditText, "  - installed: false")
		}
		// Filesystem
		auditText = append(auditText,
			"fileSystem:",
		)
		paths := []struct {
			name string
			path string
		}{
			{"System var logs", "varlog"},
			{"Custom path", "customPath"},
			{"Process descriptor logs", "descriptor"},
		}
		for _, path := range paths {
			app.customPath = homeDir()
			app.loadFiles(path.path)
			lenLogFiles := strconv.Itoa(len(app.logfiles))
			switch path.path {
			case "varlog":
				path.path = "/var/log/"
			case "customPath":
				path.path = homeDir()
			}
			auditText = append(auditText,
				"  - name: "+path.name,
				"    path: "+path.path,
				"    count: "+lenLogFiles,
			)
		}
	}
	auditText = append(auditText,
		"containerizationSystem: ",
	)
	containerizationSystems := []string{
		"docker",
		"compose",
		"podman",
		"kubernetes",
	}
	for _, cs := range containerizationSystems {
		auditText = append(auditText, "  - name: "+cs)
		switch cs {
		case "compose":
			composeBin := "docker compose"
			csCheck := app.localCommand(
				"Checking docker compose plugin installation",
				"docker", "compose", "version",
			)
			output, err := csCheck.Output()
			if err != nil {
				composeBin = "docker-compose"
				csCheck = app.localCommand(
					"Checking docker compose installation",
					composeBin, "version",
				)
				output, err = csCheck.Output()
			}
			if err == nil {
				auditText = append(auditText, "    installed: true")
				csVersion := strings.TrimSpace(string(output))
				splitVersion := strings.Split(csVersion, "version v")
				if len(splitVersion) == 2 && len(splitVersion[1]) > 0 {
					csVersion = splitVersion[1]
				} else {
					splitVersion = strings.Split(csVersion, "version ")
					if len(splitVersion) == 2 && len(splitVersion[1]) > 0 {
						csVersion = splitVersion[1]
						buildIndex := strings.Index(csVersion, ",")
						if buildIndex != -1 {
							csVersion = csVersion[:buildIndex]
						}
					}
				}
				auditText = append(auditText, "    version: "+csVersion)
				var cmd *appCommand
				logAction := "Loading docker compose stack list"
				if composeBin == "docker compose" {
					cmd = app.localCommand(
						logAction,
						"docker", "compose", "ls", "-a",
					)
				} else {
					cmd = app.localCommand(
						logAction,
						composeBin, "ls", "-a",
					)
				}
				_, err := cmd.Output()
				if err == nil {
					app.loadDockerContainer(cs)
					auditText = append(auditText, "    stacks: "+strconv.Itoa(len(app.dockerContainers)))
				} else {
					auditText = append(auditText, "    stacks: 0")
				}
			} else {
				auditText = append(auditText, "    installed: false")
			}
		case "kubernetes":
			cs = "kubectl"
			csCheck := app.localCommand(
				"Checking kubectl installation",
				cs, "version",
			)
			output, _ := csCheck.Output()
			// По умолчанию у version код возврата всегда 1, по этому проверяем вывод
			if strings.Contains(string(output), "Version:") {
				auditText = append(auditText, "    installed: true")
				// Преобразуем байты в строку и обрезаем пробелы
				csVersion := strings.TrimSpace(string(output))
				// Удаляем текст до номера версии
				if versionParts := strings.Split(csVersion, "Version: v"); len(versionParts) > 1 {
					csVersion = versionParts[1]
				}
				// Забираем первую строку
				csVersion = strings.Split(csVersion, "\n")[0]
				auditText = append(auditText, "    version: "+csVersion)
				// Определяем namespace
				currentNamespace := app.kubernetesNamespace
				app.kubernetesNamespaceStatus = app.kubernetesNamespace
				if app.kubernetesNamespace == "all" {
					app.kubernetesNamespace = "--all-namespaces"
				} else {
					app.kubernetesNamespace = "--namespace=" + app.kubernetesNamespace
				}
				// kubectl pods
				cmd := app.localCommand(
					"Loading kubernetes pod list",
					cs, "get", "pods", "--context", app.kubernetesContext, app.kubernetesNamespace,
					"-o", "jsonpath={range .items[*]}{.metadata.uid} {.metadata.name} {.status.phase}{'\\n'}{end}",
				)
				_, err = cmd.Output()
				if err == nil {
					app.loadDockerContainer(cs)
					auditText = append(auditText, "    pods: "+strconv.Itoa(len(app.dockerContainers)))
				} else {
					auditText = append(auditText, "    pods: 0")
				}
				// kubectl context
				auditText = append(auditText, "    context: ")
				auditText = append(auditText, "      current: "+app.kubernetesContext)
				cmd = app.localCommand(
					"Loading kubernetes context list",
					cs, "config", "get-contexts", "-o", "name", "--context", app.kubernetesContext,
				)
				contexts, err := cmd.Output()
				if err == nil {
					auditText = append(auditText, "      count: "+strconv.Itoa(len(strings.Split(strings.TrimSpace(string(contexts)), "\n"))))
				} else {
					auditText = append(auditText, "      count: 0")
				}
				// kubectl namespace
				auditText = append(auditText, "    namespace: ")
				auditText = append(auditText, "      current: "+currentNamespace)
				cmd = app.localCommand(
					"Loading kubernetes namespace list",
					cs, "get", "namespaces", "-o", "name", "--context", app.kubernetesContext,
				)
				namespaces, err := cmd.Output()
				if err == nil {
					auditText = append(auditText, "      count: "+strconv.Itoa(len(strings.Split(strings.TrimSpace(string(namespaces)), "\n"))))
				} else {
					auditText = append(auditText, "      count: 0")
				}
			} else {
				auditText = append(auditText, "    installed: false")
			}
		// docker/podman case
		default:
			csCheck := app.localCommand(
				"Checking "+cs+" installation",
				cs, "--version",
			)
			output, err := csCheck.Output()
			if err == nil {
				auditText = append(auditText, "    installed: true")
				csVersion := strings.TrimSpace(string(output))
				if versionParts := strings.Split(csVersion, "version "); len(versionParts) > 1 {
					csVersion = versionParts[1]
				}
				csVersion = strings.Split(csVersion, ", ")[0]
				auditText = append(auditText, "    version: "+csVersion)
				cmd := app.localCommand(
					"Loading container list",
					cs, "ps", "-a",
				)
				_, err = cmd.Output()
				if err == nil {
					app.loadDockerContainer(cs)
					auditText = append(auditText, "    containers: "+strconv.Itoa(len(app.dockerContainers)))
				} else {
					auditText = append(auditText, "    containers: 0")
				}
				// docker context
				if cs == "docker" {
					auditText = append(auditText, "    context: ")
					auditText = append(auditText, "      current: "+app.dockerContext)
					cmd = app.localCommand(
						"Loading docker context list",
						cs, "context", "ls", "-q",
					)
					contexts, err := cmd.Output()
					if err == nil {
						auditText = append(auditText, "      count: "+strconv.Itoa(len(strings.Split(strings.TrimSpace(string(contexts)), "\n"))))
					} else {
						auditText = append(auditText, "      count: 0")
					}
				}
			} else {
				auditText = append(auditText, "    installed: false")
			}
		}
	}
	for _, line := range auditText {
		fmt.Println(line)
	}
}

// Конфигурация приложения
var config Config

// Читаем конфигурацию по приоритету
func (config *Config) getConfig() (string, error) {
	var configPath string
	var configData []byte
	// 1. Из текущего каталога
	currentDir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	configPath = filepath.Join(currentDir, "config.yml")
	if configData, err = os.ReadFile(configPath); err == nil {
		return config.parseConfig(configData, configPath)
	}
	// 2. Из каталога с исполняемым файлом
	execPath, err := os.Executable()
	if err != nil {
		return "", err
	}
	configPath = filepath.Join(filepath.Dir(execPath), "config.yml")
	configData, err = os.ReadFile(configPath)
	if err == nil {
		return config.parseConfig(configData, configPath)
	}
	// 3. Из каталога etc для RHEL/CentOS/Fedora (#71)
	configPath = "/etc/lazyjournal/config.yml"
	if configData, err = os.ReadFile(configPath); err == nil {
		return config.parseConfig(configData, configPath)
	}
	// 4. Из домашнего каталога с конфигурациями текущего пользователя: ~/.config/lazyjournal/config.yml
	homePath, _ := os.UserHomeDir()
	configPath = filepath.Join(homePath, ".config", "lazyjournal", "config.yml")
	configData, err = os.ReadFile(configPath)
	if err == nil {
		return config.parseConfig(configData, configPath)
	}
	// Default
	return configPath, ErrConfigNotFound
}

// Парсинг конфигурации в формате YAML
func (config *Config) parseConfig(configData []byte, configPath string) (string, error) {
	err := yaml.Unmarshal(configData, config)
	if err != nil {
		return configPath, fmt.Errorf("%w: %w", ErrYamlSyntax, err)
	}
	return configPath, nil
}

func (app *App) setupLogging() {
	logFile, err := os.OpenFile(
		app.loggingPath,
		os.O_CREATE|os.O_WRONLY|os.O_APPEND,
		0666,
	)
	// Не включаем логирование, если файл недоступен (slog начнет писать в stderr и испортит TUI)
	if err != nil {
		return
	}
	app.loggingFile = logFile
	app.logging = true
	var logger *slog.Logger
	loggingOpts := &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}
	// Определяем режим логирования (text или json)
	if app.loggingType == "json" {
		jsonHandler := slog.NewJSONHandler(logFile, loggingOpts)
		logger = slog.New(jsonHandler)
	} else {
		textHandler := slog.NewTextHandler(logFile, loggingOpts)
		logger = slog.New(textHandler)
	}
	slog.SetDefault(logger)
	// Фиксируем запуск приложения в режиме логирования
	slog.Info("Launching lazyjournal",
		"version", appVersion,
		"os", app.getOS,
		"arch", app.getArch,
		"path", app.loggingPath,
		"format", app.loggingType,
	)
}

// Предварительная компиляция регулярных выражений для покраски вывода и их доступности в тестах
var (
	// Исключаем все до http:// (включительно) в начале строки
	trimHttpRegex = regexp.MustCompile(`^.*http://|([^a-zA-Z0-9:/._?&=+-].*)$`)
	// И после любого символа, который не может содержать в себе url
	trimHttpsRegex = regexp.MustCompile(`^.*https://|([^a-zA-Z0-9:/._?&=+-].*)$`)
	// Байты или числа в шестнадцатеричном формате: 0x2 || 0xc0000001
	hexByteRegex = regexp.MustCompile(`\b0x[0-9A-Fa-f]+\b`)
	// DateTime: YYYY-MM-DDTHH:MM:SS.MS+HH:MM || YYYY-MM-DDTHH:MM:SS.MSZ
	dateTimeRegex = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?([+-]\d{2}:\d{2}|Z))\b`)
	// Integers: Int only + Time + MAC address + Percentage (int%) + Date2 (20/03/2025)
	integersInputRegex = regexp.MustCompile(`^[^a-zA-Z]*\d+[^a-zA-Z]*$`)
	// Syslog UNIT
	syslogUnitRegex = regexp.MustCompile(`^[a-zA-Z-_.]+\[\d+\]:$`)
	// Находим символы покраски для их удаления
	ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// Дата в названии файла: DD.MM.YYYY HH:MM
	dateNameRegex = regexp.MustCompile(`\d{2}\.\d{2}\.\d{4}\s\d{2}:\d{2}`)
)

// Ошибки
var (
	ErrConfigNotFound   = errors.New("configuration file not found")
	ErrYamlSyntax       = errors.New("error yaml syntax in config file")
	ErrInvalidStat      = errors.New("invalid stat output")
	ErrPriorityNotFound = errors.New("invalid priority")
)

// Статический массив ANSI цветов для покраски названий стеков в docker compose
var uniquePrefixColorArr = []string{
	"\033[32m", // Зеленый
	"\033[33m", // Желтый
	"\033[34m", // Синий
	"\033[35m", // Пурпурный
	"\033[36m", // Голубой
}

// Статический массив для сопоставления цветов в конфигурации с атрибутами gocui
var mapColorFromConfig = map[string]gocui.Attribute{
	"default": gocui.ColorDefault,
	"green":   gocui.ColorGreen,
	"black":   gocui.ColorBlack,
	"yellow":  gocui.ColorYellow,
	"red":     gocui.ColorRed,
	"blue":    gocui.ColorBlue,
	"cyan":    gocui.ColorCyan,
	"magenta": gocui.ColorMagenta,
	"white":   gocui.ColorWhite,
}

// Статический массив для сопоставления атрибутов стиля текста в конфигурации с атрибутами gocui
var mapAttrFromConfig = map[string]gocui.Attribute{
	"bold":          gocui.AttrBold,
	"underline":     gocui.AttrUnderline,
	"reverse":       gocui.AttrReverse,
	"italic":        gocui.AttrItalic,
	"dim":           gocui.AttrDim,
	"blink":         gocui.AttrBlink,
	"strikethrough": gocui.AttrStrikeThrough,
}

func parseColorStyle(values StyleAttributes, defaultColor, inheritedFg gocui.Attribute) gocui.Attribute {
	color := defaultColor
	var style gocui.Attribute
	for _, raw := range values {
		token := strings.ToLower(strings.TrimSpace(raw))
		if c, ok := mapColorFromConfig[token]; ok {
			color = c
			continue
		}
		if a, ok := mapAttrFromConfig[token]; ok {
			style |= a
		}
	}
	// awesome-gocui наследует g.FgColor только в том случае, если TitleColor == ColorDefault
	// Определяем наследование FgColor (inheritedFg) до объединения со стилевыми атрибутами,
	// чтобы сочетание [default, bold] сохраняло заданный (отличный от default) цвет переднего плана.
	if color == gocui.ColorDefault && style != 0 {
		color = inheritedFg
	}
	return color | style
}

func (app *App) applyInterfaceColors(cfg Interface) {
	var ok bool

	lowerForegroundColor := strings.ToLower(cfg.ForegroundColor)
	app.foregroundColor, ok = mapColorFromConfig[lowerForegroundColor]
	// Если значение не найдено в массиве mapColorFromConfig, присваиваем значение по умолчанию
	if !ok {
		app.foregroundColor = gocui.ColorDefault
	}

	lowerBackgroundColor := strings.ToLower(cfg.BackgroundColor)
	app.backgroundColor, ok = mapColorFromConfig[lowerBackgroundColor]
	if !ok {
		app.backgroundColor = gocui.ColorDefault
	}

	lowerSelectedForegroundColor := strings.ToLower(cfg.SelectedForegroundColor)
	app.selectedForegroundColor, ok = mapColorFromConfig[lowerSelectedForegroundColor]
	if !ok {
		app.selectedForegroundColor = gocui.ColorBlack
	}

	lowerSelectedBackgroundColor := strings.ToLower(cfg.SelectedBackgroundColor)
	app.selectedBackgroundColor, ok = mapColorFromConfig[lowerSelectedBackgroundColor]
	if !ok {
		app.selectedBackgroundColor = gocui.ColorGreen
	}

	lowerFrameColor := strings.ToLower(cfg.FrameColor)
	app.frameColor, ok = mapColorFromConfig[lowerFrameColor]
	if !ok {
		app.frameColor = gocui.ColorDefault
	}

	lowerTitleColor := strings.ToLower(cfg.TitleColor)
	app.titleColor, ok = mapColorFromConfig[lowerTitleColor]
	if !ok {
		app.titleColor = gocui.ColorDefault
	}

	lowerSelectedFrameColor := strings.ToLower(cfg.SelectedFrameColor)
	app.selectedFrameColor, ok = mapColorFromConfig[lowerSelectedFrameColor]
	if !ok {
		app.selectedFrameColor = gocui.ColorGreen
	}

	app.selectedTitleColor = parseColorStyle(cfg.SelectedTitleColor, gocui.ColorGreen, app.foregroundColor)

	lowerErrorColor := strings.ToLower(cfg.ErrorColor)
	app.errorColor, ok = mapColorFromConfig[lowerErrorColor]
	if !ok {
		app.errorColor = gocui.ColorRed
	}

	app.journalListFrameColor = app.frameColor
	app.fileSystemFrameColor = app.frameColor
	app.dockerFrameColor = app.frameColor
}

// Функция получения списка всех доступных полей в журналах или списка загрузкок системы для проверки значения флага
func (app *App) journalCheck(mode string) ([]string, error) {
	var flag string
	// Фиксируем событие для логирования
	var action string
	cli := "journalctl"
	switch mode {
	case "units":
		cli = "systemctl"
		flag = "--type=help"
		action = "Loading systemd unit type list"
	case "fields":
		flag = "--fields"
		action = "Loading journald field list"
	case "boots":
		flag = "--list-boots"
		action = "Loading journald boot list"
	}
	cmd := app.command(
		action,
		context.TODO(),
		cli, "--no-pager", flag,
	)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", string(output), err)
	} else {
		return strings.Split(strings.TrimSpace(string(output)), "\n"), nil
	}
}

// ---------------------------------------- exec.Command (local/ssh) ----------------------------------------

// Функция для опредиления название удаленной системы с timeout в 5 секунд
func (app *App) remoteGetOS() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := app.sshCommand(
		"Getting OS on remote host",
		ctx, app.sshOptions, "uname", "-s",
	)
	cmd.WaitDelay = 5 * time.Second
	// Извлекаем комбинированный вывод (захватываем stdout и stderr) для вывода ошибки подключения
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.TrimSpace(string(output)), err)
	} else {
		return strings.ToLower(strings.TrimSpace(string(output))), nil
	}
}

// Экранирует аргумент для безопасной передачи в удаленную оболочку через ssh
func shellQuote(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// Функция формирования команды для локального выполнения или через ssh
func sshExec(ctx context.Context, sshMode bool, sshOptions []string, name string, args ...string) *exec.Cmd {
	if !sshMode {
		if ctx != nil {
			return exec.CommandContext(ctx, name, args...)
		}
		return exec.Command(name, args...)
	}
	// Экранируем аргументы удаленной команды, чтобы ssh не терял пробелы и glob-символы
	remoteArgs := make([]string, 0, len(args)+1)
	remoteArgs = append(remoteArgs, shellQuote(name))
	for _, arg := range args {
		remoteArgs = append(remoteArgs, shellQuote(arg))
	}
	// Копируем опции ssh, чтобы append не изменял общий массив
	sshArgs := make([]string, 0, len(sshOptions)+1)
	sshArgs = append(sshArgs, sshOptions...)
	sshArgs = append(sshArgs, strings.Join(remoteArgs, " "))
	if ctx != nil {
		return exec.CommandContext(ctx, "ssh", sshArgs...)
	}
	return exec.Command("ssh", sshArgs...)
}

// Обертка для sshExec с параметрами подключения текущего приложения
func (app *App) sshExec(ctx context.Context, name string, args ...string) *exec.Cmd {
	return sshExec(ctx, app.sshMode, app.sshOptions, name, args...)
}

// Обертка над exec.Cmd, которая пишет в лог событие (action), запускаемую команду, ошибки выполнения и пустой вывод.
// Команда в логе экранируется так, чтобы ее можно было скопировать в консоль и проверить вручную.
type appCommand struct {
	*exec.Cmd
	app     *App
	action  string
	command string
	remote  bool
	logged  bool
}

// Создает внешнюю команду с учетом режима ssh и логирует ее запуск
func (app *App) command(action string, ctx context.Context, name string, args ...string) *appCommand {
	cmd := app.sshExec(ctx, name, args...)
	return app.wrapCommand(action, cmd, name, args, app.sshMode)
}

// Создает локальную команду даже при включенном режиме ssh (например, для временных файлов и диагностики audit)
func (app *App) localCommand(action string, name string, args ...string) *appCommand {
	return app.wrapCommand(action, exec.Command(name, args...), name, args, false)
}

// Создает ssh-команду с явно переданными опциями подключения
func (app *App) sshCommand(action string, ctx context.Context, sshOptions []string, name string, args ...string) *appCommand {
	cmd := sshExec(ctx, true, sshOptions, name, args...)
	return app.wrapCommand(action, cmd, name, args, true)
}

// Оборачивает готовый *exec.Cmd в *appCommand
func (app *App) wrapCommand(action string, cmd *exec.Cmd, name string, args []string, remote bool) *appCommand {
	command := formatCommandLine(append([]string{name}, args...), remote || runtime.GOOS != "windows")
	return &appCommand{Cmd: cmd, app: app, action: action, command: command, remote: remote}
}

// logExec пишет команду в лог один раз перед ее запуском.
func (c *appCommand) logExec() {
	if !c.app.logging || c.logged {
		return
	}
	c.logged = true
	attrs := []any{
		"action", c.action,
		"command", c.command,
		"mode", map[bool]string{true: "ssh", false: "local"}[c.remote],
	}
	// Для ssh дополнительно фиксируем фактическую локальную команду, чтобы ее можно было повторить вместе с параметрами подключения
	if c.remote {
		attrs = append(attrs, "ssh", formatCommandLine(c.Args, runtime.GOOS != "windows"))
	}
	slog.Info("exec", attrs...)
}

// Собирает команду в виде, пригодном для копирования в консоль
func formatCommandLine(args []string, posix bool) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quoteCommandArg(arg, posix)
	}
	return strings.Join(quoted, " ")
}

// Экранирует один аргумент команды
// POSIX - одинарными кавычками
// Windows - двойными кавычками
func quoteCommandArg(arg string, posix bool) string {
	if posix {
		if arg == "" {
			return "''"
		}
		if !strings.ContainsAny(arg, " \t\n\r\"'\\$`;&|<>()*?[]{}!~#") {
			return arg
		}
		return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	// Windows: заключение в двойные кавычки для cmd/PowerShell
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\n\r\"&|<>^") {
		return arg
	}
	return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
}

// Выполняет команду и возвращает stdout (результат пишется в лог)
func (c *appCommand) Output() ([]byte, error) {
	c.logExec()
	output, err := c.Cmd.Output()
	c.logResult(err, output)
	return output, err
}

// Выполняет команду и возвращает stdout и stderr (результат пишется в лог)
func (c *appCommand) CombinedOutput() ([]byte, error) {
	c.logExec()
	output, err := c.Cmd.CombinedOutput()
	c.logResult(err, output)
	return output, err
}

// Выполняет команду без возврата вывода (результат пишется в лог)
func (c *appCommand) Run() error {
	c.logExec()
	err := c.Cmd.Run()
	c.logResult(err, nil)
	return err
}

// Запускает команду без ожидания завершения (запуск пишется в лог)
func (c *appCommand) Start() error {
	c.logExec()
	err := c.Cmd.Start()
	if err != nil {
		c.logResult(err, nil)
	}
	return err
}

// Ожидает завершения запущенной команды (ошибка пишется в лог)
func (c *appCommand) Wait() error {
	c.logExec()
	err := c.Cmd.Wait()
	if err != nil {
		c.logResult(err, nil)
	}
	return err
}

// Пишет в лог результат выполнения команды
// При ошибке - предупреждение с кодом завершения и текстом сообщения (первые 4096 символов)
// При успехе без вывода
func (c *appCommand) logResult(err error, output []byte) {
	if !c.app.logging {
		return
	}
	attrs := []any{
		"action", c.action,
		"command", c.command,
	}
	if c.ProcessState != nil {
		attrs = append(attrs, "exitCode", c.ProcessState.ExitCode())
	}
	if err != nil {
		attrs = append(attrs, "error", err)
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			attrs = append(attrs, "stderr", trimCommandOutput(string(exitErr.Stderr)))
		} else if len(output) > 0 {
			attrs = append(attrs, "output", trimCommandOutput(string(output)))
		}
		slog.Warn("Command failed", attrs...)
		return
	}
	if len(output) == 0 {
		slog.Debug("Command completed without output", attrs...)
	}
}

// trimCommandOutput ограничивает размер вывода в логе, чтобы не раздувать файл.
func trimCommandOutput(output string) string {
	const maxLen = 4096
	if len(output) <= maxLen {
		return output
	}
	return output[:maxLen] + "... (truncated)"
}

// ---------------------------------------- gocui ----------------------------------------

// Объявляем GUI
var g *gocui.Gui

func runGoCui(mock bool) {
	// Инициализация значений по умолчанию + компиляция регулярных выражений для покраски
	app := &App{
		sshMode:                 false,
		testMode:                false,
		mouseSupport:            true,
		wrapSupport:             true,
		dockerStreamLogs:        false,
		dockerStreamMode:        "stream",
		dockerContext:           "default",
		podmanContext:           "nil",
		kubernetesContext:       "default",
		kubernetesNamespace:     "all",
		kubernetesPreviousPods:  "current",
		startServices:           0, // начальная позиция списка юнитов
		selectedJournal:         0, // начальный индекс выбранного журнала
		startFiles:              0,
		selectedFile:            0,
		startDockerContainers:   0,
		selectedDockerContainer: 0,
		debugLoadTime:           "0s",
		debugColorTime:          "0s",
		selectFilterMode:        "exact",
		timestampFilterView:     false,
		sinceDateFilterMode:     false,
		untilDateFilterMode:     false,
		sinceFilterDate:         time.Now(),
		untilFilterDate:         time.Now().AddDate(0, 0, 1),
		limitFilterDate:         time.Now().AddDate(0, 0, 1),
		autoScroll:              true,
		trimHttpRegex:           trimHttpRegex,
		trimHttpsRegex:          trimHttpsRegex,
		hexByteRegex:            hexByteRegex,
		dateTimeRegex:           dateTimeRegex,
		integersInputRegex:      integersInputRegex,
		syslogUnitRegex:         syslogUnitRegex,
		keybindingsEnabled:      true,
		timestampDocker:         true,
		streamTypeDocker:        true,
		lastCurrentView:         "services",
		backCurrentView:         false,
		dockerCompose:           "docker compose",
		uniquePrefixColorMap:    make(map[string]string),
		userNameSet:             make(map[string]struct{}),
	}

	// Значения по умолчанию
	app.globalCurrentView = "filterList"

	// Фиксируем дату для фильтрации
	app.sinceFilterText = app.sinceFilterDate.Format("2006-01-02")
	app.untilFilterText = app.untilFilterDate.Format("2006-01-02")

	// Определяем используемую ОС (linux/darwin/*bsd/windows) и архитектуру
	app.getOS = runtime.GOOS
	app.getArch = runtime.GOARCH
	// Аргументы
	help := flag.Bool("help", false, helpDescription)
	flag.BoolVar(help, "h", false, helpDescription)
	version := flag.Bool("version", false, versionDescription)
	flag.BoolVar(version, "v", false, versionDescription)
	configFlag := flag.Bool("config", false, configDescription)
	flag.BoolVar(configFlag, "g", false, configDescription)
	audit := flag.Bool("audit", false, auditDescription)
	flag.BoolVar(audit, "a", false, auditDescription)
	loggingFlag := flag.Bool("logging", false, loggingDescription)
	flag.BoolVar(loggingFlag, "l", false, loggingDescription)
	// Общие настройки
	disableScroll := flag.Bool("tail-mode-disable", false, tailModeDisableDescription)
	flag.BoolVar(disableScroll, "d", false, tailModeDisableDescription)
	tailFlag := flag.String("tail-lines", "10000", tailLinesDescription)
	flag.StringVar(tailFlag, "t", "10000", tailLinesDescription)
	updateFlag := flag.Int("update-interval", 5, updateIntervalDescription)
	flag.IntVar(updateFlag, "u", 5, updateIntervalDescription)
	ignoreCaseFilterFlag := flag.Bool("ignore-case-filter", false, ignoreCaseFilterDescription)
	flag.BoolVar(ignoreCaseFilterFlag, "i", false, ignoreCaseFilterDescription)
	minSymbolFilterFlag := flag.Int("min-symbols-filter", 3, minSymbolsFilterDescription)
	flag.IntVar(minSymbolFilterFlag, "F", 3, minSymbolsFilterDescription)
	delayFilterFlag := flag.Int("delay-filter", 500, delayFilterDescription)
	flag.IntVar(delayFilterFlag, "y", 500, delayFilterDescription)
	timezoneFilterFlag := flag.String("timezone-filter", "+00:00", timezoneFilterDescription)
	flag.StringVar(timezoneFilterFlag, "T", "+00:00", timezoneFilterDescription)
	mouseDisable := flag.Bool("mouse-disable", false, mouseDisableDescription)
	flag.BoolVar(mouseDisable, "m", false, mouseDisableDescription)
	wrapModeDisable := flag.Bool("wrap-disable", false, wrapDisableDescription)
	flag.BoolVar(wrapModeDisable, "w", false, wrapDisableDescription)
	colorDisableFlag := flag.Bool("color-disable", false, colorDisableDescription)
	flag.BoolVar(colorDisableFlag, "C", false, colorDisableDescription)
	// Специфические настройки
	unitTypeFlag := flag.String("unit-types", "service", unitTypeDescription)
	flag.StringVar(unitTypeFlag, "U", "service", unitTypeDescription)
	journalFieldFlag := flag.String("journal-field", "SYSLOG_IDENTIFIER", journalFieldDescription)
	flag.StringVar(journalFieldFlag, "j", "SYSLOG_IDENTIFIER", journalFieldDescription)
	journalPriorityFlag := flag.String("journal-priority", "debug", journalPriorityDescription)
	flag.StringVar(journalPriorityFlag, "J", "debug", journalPriorityDescription)
	journalBootFlag := flag.String("journal-boot", "all", journalBootDescription)
	flag.StringVar(journalBootFlag, "b", "all", journalBootDescription)
	pathFlag := flag.String("custom-path", "", pathDescription)
	flag.StringVar(pathFlag, "p", "", pathDescription)
	dockerStreamFlag := flag.Bool("docker-stream-only", false, dockerStreamOnlyDescription)
	flag.BoolVar(dockerStreamFlag, "o", false, dockerStreamOnlyDescription)
	dockerContextFlag := flag.String("docker-context", "default", dockerContextDescription)
	flag.StringVar(dockerContextFlag, "D", "default", dockerContextDescription)
	podmanContextFlag := flag.String("podman-context", "", podmanContextDescription)
	flag.StringVar(podmanContextFlag, "P", "", podmanContextDescription)
	kubernetesContextFlag := flag.String("kubernetes-context", "default", kubernetesContextDescription)
	flag.StringVar(kubernetesContextFlag, "K", "default", kubernetesContextDescription)
	kubernetesNamespaceFlag := flag.String("kubernetes-namespace", "all", namespaceDescription)
	flag.StringVar(kubernetesNamespaceFlag, "n", "all", namespaceDescription)
	// cli (command-line mode)
	commandColor := flag.Bool("command-color", false, commandColorDescription)
	flag.BoolVar(commandColor, "c", false, commandColorDescription)
	commandExact := flag.String("command-exact", "", commandExactDescription)
	flag.StringVar(commandExact, "e", "", commandExactDescription)
	commandFuzzy := flag.String("command-fuzzy", "", commandFuzzyDescription)
	flag.StringVar(commandFuzzy, "f", "", commandFuzzyDescription)
	commandRegex := flag.String("command-regex", "", commandRegexDescription)
	flag.StringVar(commandRegex, "r", "", commandRegexDescription)
	// ssh
	sshModeFlag := flag.String("ssh", "", sshDescription)
	flag.StringVar(sshModeFlag, "s", "", sshDescription)

	// Обработка аргументов
	flag.Parse()

	if *help {
		showHelp()
		os.Exit(0)
	}

	if *version {
		fmt.Println(appVersion)
		os.Exit(0)
	}

	if *configFlag {
		showConfig()
		os.Exit(0)
	}

	// Проверяем и извлекаем значения настроек для флагов из конфигурации (#27)
	_, errConfig := config.getConfig()
	if errConfig != nil && !*audit {
		fmt.Println(errConfig)
	}

	// Берем значение из конфигурации, если значение в конфигурации не пустое и значение флага по умолчанию
	if config.Settings.LoggingEnable != "" && !*loggingFlag {
		// Проверяем значение в конфигурации
		if strings.EqualFold(config.Settings.LoggingEnable, "true") {
			// Включаем режим логирования
			*loggingFlag = true
		}
	}

	// Настройки логирования из конфигурации
	if config.Settings.LoggingPath != "" {
		app.loggingPath = config.Settings.LoggingPath
	} else {
		app.loggingPath = "lazyjournal.log"
	}

	if config.Settings.LoggingType == "text" || config.Settings.LoggingType == "json" {
		app.loggingType = config.Settings.LoggingType
	} else {
		app.loggingType = "text"
	}

	// Включаем логирование до audit и ssh-проверки, чтобы в лог попали диагностические команды и подключение к удаленному хосту
	if *loggingFlag {
		app.setupLogging()
	}

	if *audit {
		app.showAudit()
		if app.loggingFile != nil {
			_ = app.loggingFile.Close()
		}
		os.Exit(0)
	}

	// Включаем режим ssh до проверки флагов journald, чтобы проверки (unit-types/journal-field/journal-boot) выполнялись на удаленном хосте
	commandLineMode := *commandColor || *commandExact != "" || *commandFuzzy != "" || *commandRegex != ""
	if !commandLineMode {
		if *sshModeFlag != "" {
			options := strings.Fields(*sshModeFlag)
			app.sshOptions = options
			remoteOS, err := app.remoteGetOS()
			if err != nil {
				app.sshMode = false
				app.sshStatus = "false"
				app.getOS = runtime.GOOS
			} else {
				app.sshMode = true
				// Забираем только название хоста в статус
				app.sshStatus = options[0]
				app.getOS = remoteOS
			}
		} else {
			app.sshStatus = "false"
		}
	}

	// -d/tail-mode-disable
	if config.Settings.TailModeDisable != "" && !*disableScroll {
		if strings.EqualFold(config.Settings.TailModeDisable, "true") {
			*disableScroll = true
		}
	}

	if *disableScroll {
		app.disableAutoScroll = true
		app.autoScroll = false
	}

	// -t/--tail-lines
	if config.Settings.TailModeLines != "" && *tailFlag == "10000" {
		tailFlag = &config.Settings.TailModeLines
	}

	// Проверяем значение флага -t/--tail-lines на валидность
	switch *tailFlag {
	case "200", "500", "1000", "5000", "10000", "20000", "30000", "40000", "50000", "100000", "150000", "200000":
		app.logViewCount = *tailFlag
	default:
		if *tailFlag != config.Settings.TailModeLines {
			// Если ошибка в флаге, возвращяем ошибку
			fmt.Println("Available values for tail mode: 200, 500, 1000, 5000, 10000, 20000, 30000, 40000, 50000, 100000, 150000 or 200000 (default: 10K lines)")
			if app.loggingFile != nil {
				_ = app.loggingFile.Close()
			}
			os.Exit(1)
		} else {
			// Если ошибка в конфигурации (или значение не задано), задаем значение по умолчанию
			app.logViewCount = "10000"
		}
	}

	// -u/--update-interval
	if config.Settings.UpdateInterval != "" && *updateFlag == 5 {
		updateIntervalInt, err := strconv.Atoi(config.Settings.UpdateInterval)
		if err == nil {
			updateFlag = &updateIntervalInt
		}
	}

	// Проверяем значение флага -u/--update-interval на валидность
	if *updateFlag >= 2 && *updateFlag <= 10 {
		app.logUpdateSeconds = *updateFlag
	} else {
		updateIntervalInt, err := strconv.Atoi(config.Settings.UpdateInterval)
		if err == nil && *updateFlag != updateIntervalInt {
			fmt.Println("Valid range: 2-10 (default: 5 seconds)")
			if app.loggingFile != nil {
				_ = app.loggingFile.Close()
			}
			os.Exit(1)
		} else {
			app.logUpdateSeconds = 5
		}
	}

	// -i/--ignore-case-filter (#94)
	if config.Settings.IgnoreCaseFilter != "" && !*ignoreCaseFilterFlag {
		if strings.EqualFold(config.Settings.IgnoreCaseFilter, "true") {
			*ignoreCaseFilterFlag = true
		}
	}

	if *ignoreCaseFilterFlag {
		app.ignoreCaseFilter = true
	}

	// -F/--min-symbols-filter
	if config.Settings.MinSymbolFilter != "" && *minSymbolFilterFlag == 3 {
		minSymbolFilterInt, err := strconv.Atoi(config.Settings.MinSymbolFilter)
		if err == nil {
			minSymbolFilterFlag = &minSymbolFilterInt
		}
	}

	// Проверяем значение флага -F/--min-symbols-filter на валидность
	if *minSymbolFilterFlag >= 1 && *minSymbolFilterFlag <= 10 {
		app.minSymbolFilter = *minSymbolFilterFlag
	} else {
		minSymbolFilterInt, err := strconv.Atoi(config.Settings.MinSymbolFilter)
		if err == nil && *minSymbolFilterFlag != minSymbolFilterInt {
			fmt.Println("Valid range: 1-10 (default: 3 symbols)")
			if app.loggingFile != nil {
				_ = app.loggingFile.Close()
			}
			os.Exit(1)
		} else {
			app.minSymbolFilter = 3
		}
	}

	// -y/--delay-filter (#91)
	if config.Settings.DelayFilter != "" && *delayFilterFlag == 500 {
		delayFilterInt, err := strconv.Atoi(config.Settings.DelayFilter)
		if err == nil {
			delayFilterFlag = &delayFilterInt
		}
	}

	// Проверяем значение флага --delay-filter на валидность (задержка дебаунса фильтра в мс)
	if *delayFilterFlag >= 100 && *delayFilterFlag <= 2000 {
		app.filterDebounce = time.Duration(*delayFilterFlag) * time.Millisecond
	} else {
		delayFilterInt, err := strconv.Atoi(config.Settings.DelayFilter)
		if err == nil && *delayFilterFlag != delayFilterInt {
			fmt.Println("Valid range: 100-2000 (default: 500 milliseconds)")
			if app.loggingFile != nil {
				_ = app.loggingFile.Close()
			}
			os.Exit(1)
		} else {
			app.filterDebounce = 500 * time.Millisecond
		}
	}

	//  -T/--timezone-filter
	if config.Settings.TimezoneFilter != "" && *timezoneFilterFlag == "+00:00" {
		timezoneFilterFlag = &config.Settings.TimezoneFilter
	}

	// Значение для временной зоны по умолчанию
	app.timezoneFilter = "+00:00"
	// Проверяем формат временной зоны для флага -T/--timezone-filter на валидность
	checkTimezone := regexp.MustCompile(`^[+-][0-9]{2}:[0-9]{2}$`)
	if checkTimezone.MatchString(*timezoneFilterFlag) {
		app.timezoneFilter = *timezoneFilterFlag
	}

	// -m/--mouse-disable
	if config.Settings.MouseDisable != "" && !*mouseDisable {
		if strings.EqualFold(config.Settings.MouseDisable, "true") {
			*mouseDisable = true
		}
	}

	if *mouseDisable {
		app.mouseSupport = false
	}

	// -w/--wrap-disable
	if config.Settings.WrapModeDisable != "" && !*wrapModeDisable {
		if strings.EqualFold(config.Settings.WrapModeDisable, "true") {
			*wrapModeDisable = true
		}
	}

	if *wrapModeDisable {
		app.wrapSupport = false
	}

	// -C/--color-disable
	if config.Settings.ColorModeDisable != "" && !*colorDisableFlag {
		if strings.EqualFold(config.Settings.ColorModeDisable, "true") {
			*colorDisableFlag = true
		}
	}

	if *colorDisableFlag {
		app.colorModeDisable = true
	}

	if config.Settings.ColorActionsDisable != "" {
		if strings.EqualFold(config.Settings.ColorActionsDisable, "true") {
			app.colorActionsDisable = true
		}
	}

	// -U/--unit-types
	if config.Settings.UnitType != "" && *unitTypeFlag == "service" {
		app.unitType = config.Settings.UnitType
	} else {
		app.unitType = *unitTypeFlag
	}

	// Проверяем значение флага -U/--unit-types на валидность и возвращяем список всех существующих типов юнитов
	if app.unitType != "service" {
		unitTypesList, unitTypesErr := app.journalCheck("units")
		if unitTypesErr == nil {
			unitFlagArr := strings.SplitSeq(app.unitType, ",")
			for unit := range unitFlagArr {
				if !slices.Contains(unitTypesList, unit) {
					unitTypesList = unitTypesList[1:]
					unitTypesString := strings.Join(unitTypesList, ", ")
					fmt.Println("Unit type " + unit + " not found")
					fmt.Println("Available unit types: " + unitTypesString)
					os.Exit(1)
				}
			}
		}
	}

	// -j/--journal-field
	if config.Settings.JournalField != "" && *journalFieldFlag == "SYSLOG_IDENTIFIER" {
		app.journalField = config.Settings.JournalField
	} else {
		app.journalField = *journalFieldFlag
	}

	// Проверяем значение флага -j/--journal-field на валидность и возвращяем список существующих полей
	if app.journalField != "SYSLOG_IDENTIFIER" {
		fieldList, fieldErr := app.journalCheck("fields")
		if fieldErr == nil {
			if !slices.Contains(fieldList, app.journalField) {
				journaldFieldString := strings.Join(fieldList, ", ")
				fmt.Println("Field " + app.journalField + " not found")
				fmt.Println("Available fields: " + journaldFieldString)
				os.Exit(1)
			}
		}
	}

	// -J/--journal-priority
	// Приоритет у переданного флага, по умолчанию берем значение из конфигурации
	priorityFlagPassed := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "journal-priority" || f.Name == "J" {
			priorityFlagPassed = true
		}
	})
	priority, priorityErr := resolveJournalPriority(priorityFlagPassed, *journalPriorityFlag, config.Settings.JournalPriority)
	if priorityErr != nil {
		fmt.Println(priorityErr)
		fmt.Println("Available journald priorities: debug, info, notice, warn, err, crit, alert, emerg")
		fmt.Println("Windows aliases: Verbose, Information, Warning, Error, Critical")
		os.Exit(1)
	}
	app.journalPriority = priority

	// -b/--journal-boot
	// Приоритет у переданного флага, или берем значение из конфигурации
	bootFlagPassed := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "journal-boot" || f.Name == "b" {
			bootFlagPassed = true
		}
	})
	app.journalBootPeriod = resolveJournalBoot(bootFlagPassed, *journalBootFlag, config.Settings.JournalBootPeriod)
	// Запоминаем исходное значение для 4-го состояния цикла хоткея (без дублей all/0/-1)
	app.journalBootInitial = app.journalBootPeriod
	app.journalBootInitialSet = app.journalBootPeriod != "all" &&
		app.journalBootPeriod != "0" &&
		app.journalBootPeriod != "-1"

	// Проверяем значение флага -b/--journal-boot на валидность и возвращяем список загрузок системы
	if app.journalBootPeriod != "all" {
		bootsList, bootsErr := app.journalCheck("boots")
		if bootsErr == nil {
			// Переварачиваем массив
			slices.Reverse(bootsList)
			// Извлекаем номера загрузок в новый массив для проверки переданного значения
			bootNumbers := make([]string, 0, len(bootsList))
			for _, line := range bootsList {
				fields := strings.Fields(line)
				if len(fields) == 0 {
					continue
				}
				bootNumber := fields[0]
				bootNumbers = append(bootNumbers, bootNumber)
			}
			if !slices.Contains(bootNumbers, app.journalBootPeriod) {
				fmt.Println("Boot number " + app.journalBootPeriod + " not found")
				fmt.Println("Available list boots:")
				for _, line := range bootsList {
					fmt.Println(line)
				}
				os.Exit(1)
			}
		}
	}

	// -p/--custom-path
	if config.Settings.CustomPath != "" && *pathFlag == "" {
		pathFlag = &config.Settings.CustomPath
	}

	if (app.getOS != "windows" && strings.HasPrefix(*pathFlag, "/")) ||
		(app.getOS == "windows" && (strings.Contains(*pathFlag, ":\\") || strings.Contains(*pathFlag, ":/"))) {
		app.customPath = *pathFlag
		app.customPath = strings.TrimSuffix(app.customPath, "/")
		app.customPath = strings.TrimSuffix(app.customPath, "\\")
		app.customPath = strings.ReplaceAll(app.customPath, "//", "/")
		app.customPath = strings.ReplaceAll(app.customPath, "\\\\", "\\")
	} else {
		if *pathFlag != config.Settings.CustomPath {
			fmt.Println("Invalid custom path for " + app.getOS + ": " + *pathFlag)
			os.Exit(1)
		} else {
			app.customPath = homeDir()
		}
	}

	// -o/--docker-stream-only
	if config.Settings.DockerStreamOnly != "" && !*dockerStreamFlag {
		if strings.EqualFold(config.Settings.DockerStreamOnly, "true") {
			*dockerStreamFlag = true
		}
	}

	if *dockerStreamFlag {
		app.dockerStreamLogs = true
		app.dockerStreamLogsStatus = app.dockerStreamMode
	} else {
		// Проверяем доступность директории на чтение
		dir := "/var/lib/docker/containers"
		f, err := os.Open(dir)
		if err != nil {
			app.dockerStreamLogsStatus = app.dockerStreamMode
			app.dockerStreamLogs = true
		} else {
			// Пробуем прочитать имя первого элемента (проверить список файлов/директорий)
			_, err = f.Readdirnames(1)
			_ = f.Close()
			if err != nil {
				app.dockerStreamLogsStatus = app.dockerStreamMode
				app.dockerStreamLogs = true
			} else {
				app.dockerStreamLogsStatus = "json"
			}
		}
	}

	// -D/--docker-context
	if config.Settings.DockerContext != "" && *dockerContextFlag == "default" {
		dockerContextFlag = &config.Settings.DockerContext
	}

	app.dockerContext = *dockerContextFlag

	// -P/--podman-context
	// Если в конфигурации не задано значение и значение флага по умолчанию пустое, то присваиваем значение из конфигурации
	if config.Settings.PodmanContext != "" && *podmanContextFlag == "" {
		podmanContextFlag = &config.Settings.PodmanContext
	}

	app.podmanContext = *podmanContextFlag

	// -K/--kubernetes-context
	if config.Settings.KubernetesContext != "" && *kubernetesContextFlag == "default" {
		kubernetesContextFlag = &config.Settings.KubernetesContext
	}

	app.kubernetesContext = *kubernetesContextFlag

	// -n/--kubernetes-namespace
	if config.Settings.KubernetesNamespace != "" && *kubernetesNamespaceFlag == "all" {
		kubernetesNamespaceFlag = &config.Settings.KubernetesNamespace
	}

	app.kubernetesNamespaceStatus = *kubernetesNamespaceFlag

	if *kubernetesNamespaceFlag == "all" {
		app.kubernetesNamespace = "--all-namespaces"
	} else {
		app.kubernetesNamespace = "--namespace=" + *kubernetesNamespaceFlag
	}

	// Определяем режимы фильтрации для статуса
	app.setStatusDateFilter()
	app.setStatusBootFilter()

	// Определяем списки в панелях по умолчанию при запуске интерфейса (#37)

	switch config.Interface.SystemLogList {
	case "userUnits", "systemJournals", "kernelBoot", "auditd":
		app.selectUnits = config.Interface.SystemLogList
	default:
		app.selectUnits = "systemUnits"
	}

	switch config.Interface.FileLogList {
	case "customPath", "descriptor":
		app.selectPath = config.Interface.FileLogList
	default:
		app.selectPath = "varlog"
	}

	switch config.Interface.ContainerLogList {
	case "compose", "podman", "kubernetes":
		app.selectContainerizationSystem = config.Interface.ContainerLogList
	default:
		app.selectContainerizationSystem = "docker"
	}

	// Включение фильтрации по дате при запуске интерфейса (за сегодняшний день по умолчанию)

	if config.Interface.SinceDateFilterMode != "" {
		if strings.EqualFold(config.Interface.SinceDateFilterMode, "true") {
			app.sinceDateFilterMode = true
		}
	}

	if config.Interface.UntilDateFilterMode != "" {
		if strings.EqualFold(config.Interface.UntilDateFilterMode, "true") {
			app.untilDateFilterMode = true
		}
	}

	// Извлекаем цвета из конфигурации для покраски интерфейса
	app.applyInterfaceColors(config.Interface)

	// Определяем переменные и массивы для покраски вывода

	// Текущее имя хоста
	app.hostName, _ = os.Hostname()
	// Удаляем доменную часть, если она есть
	if strings.Contains(app.hostName, ".") {
		app.hostName = strings.Split(app.hostName, ".")[0]
	}
	// Текущее имя пользователя
	currentUser, _ := user.Current()
	app.userName = currentUser.Username
	// Удаляем доменную часть, если она есть
	if strings.Contains(app.userName, "\\") {
		app.userName = strings.Split(app.userName, "\\")[1]
	}
	// Определяем букву системного диска с установленной ОС Windows
	app.systemDisk = os.Getenv("SystemDrive")
	if len(app.systemDisk) >= 1 {
		app.systemDisk = string(app.systemDisk[0])
	} else {
		app.systemDisk = "C"
	}
	// Имена пользователей
	passwd, _ := os.Open("/etc/passwd")
	scanner := bufio.NewScanner(passwd)
	for scanner.Scan() {
		line := scanner.Text()
		userName := strings.Split(line, ":")
		if len(userName) > 0 {
			app.userNameArray = append(app.userNameArray, userName[0])
			app.userNameSet[userName[0]] = struct{}{}
		}
	}

	// В режимах командной строки стандартный ввод (stdin) считывается однократно.
	// Фильтрация и раскрашивание объединены в единый потоковый конвейер.
	switch {
	case *commandExact != "":
		app.commandLineExact(*commandExact, *commandColor)
		return
	case *commandFuzzy != "":
		app.commandLineFuzzy(*commandFuzzy, *commandColor)
		return
	case *commandRegex != "":
		// Компилируем и проверяем регулярное выражение
		regex, err := compileFilterRegex(*commandRegex, app.ignoreCaseFilter)
		if err != nil {
			fmt.Println("Regular expression syntax error")
			os.Exit(1)
		}
		app.commandLineRegex(regex, *commandColor)
		return
	case *commandColor:
		app.commandLineColor(false)
		return
	}

	// Включаем режим ssh и заполняем параметры (включая sudo и другие стандартные опции ssh подключения)
	// Инициализация выполняется до проверки флагов journald

	// This probe is only needed by the TUI. Keeping it out of command-line mode
	// avoids starting Docker while processing piped input.
	composeVer := app.command(
		"Checking docker compose plugin installation",
		context.TODO(),
		"docker", "compose", "version",
	)
	_, composeErr := composeVer.Output()
	if composeErr != nil {
		app.dockerCompose = "docker-compose"
	}

	// Создаем GUI
	var err error
	if mock {
		g, err = gocui.NewGui(gocui.OutputSimulator, true) // 1-й параметр для режима работы терминала (tcell) и 2-й параметр для форка
	} else {
		g, err = gocui.NewGui(gocui.OutputNormal, true)
	}
	if err != nil {
		log.Panicln(err)
	}
	// Закрываем GUI после завершения
	defer g.Close()

	app.gui = g
	// Функция, которая будет вызываться при обновлении интерфейса
	g.SetManagerFunc(app.layout)

	// Включить поддержку мыши
	g.Mouse = app.mouseSupport

	// Цветовая схема GUI
	g.FgColor = app.foregroundColor // foreground (цвет текста по умолчанию)
	g.BgColor = app.backgroundColor // background (фон всего интерфейса)

	// Привязка клавиш для работы с интерфейсом из функции setupKeybindings()
	if err := app.setupKeybindings(); err != nil {
		log.Panicln("Error key bindings", err)
	}

	// Выполняем layout для инициализации интерфейса
	if err := app.layout(g); err != nil {
		log.Panicln(err)
	}

	// Фиксируем текущее количество видимых строк в терминале (-1 заголовок)
	if v, err := g.View("services"); err == nil {
		_, viewHeight := v.Size()
		app.maxVisibleServices = viewHeight
	}
	// Загрузка списка служб или событий Windows
	if app.getOS == "windows" {
		v, err := g.View("services")
		if err != nil {
			log.Panicln(err)
		}
		v.Title = " Windows Events (0) "
		// Загружаем список событий Windows в горутине
		go func() {
			app.loadWinEvents()
		}()
	} else {
		app.loadServices(app.selectUnits)
	}

	// Filesystem
	if v, err := g.View("varLogs"); err == nil {
		_, viewHeight := v.Size()
		app.maxVisibleFiles = viewHeight
	}

	// Определяем ОС и загружаем файловые журналы
	if app.getOS == "windows" {
		selectedVarLog, err := g.View("varLogs")
		if err != nil {
			log.Panicln(err)
		}
		g.Update(func(g *gocui.Gui) error {
			selectedVarLog.Clear()
			_, _ = fmt.Fprintln(selectedVarLog, "Searching log files...")
			selectedVarLog.Highlight = false
			return nil
		})
		selectedVarLog.Title = " < Program Files (0) > "
		app.selectPath = "ProgramFiles"
		// Загружаем список файлов Windows в горутине
		go func() {
			app.loadWinFiles(app.selectPath)
		}()
	} else {
		app.loadFiles(app.selectPath)
	}

	// Docker
	if v, err := g.View("docker"); err == nil {
		_, viewHeight := v.Size()
		app.maxVisibleDockerContainers = viewHeight
	}
	app.loadDockerContainer(app.selectContainerizationSystem)

	// Устанавливаем фокус на окно с журналами по умолчанию
	if _, err := g.SetCurrentView("filterList"); err != nil {
		return
	}

	// Горутина для автоматического обновления вывода журнала каждые n (logUpdateSeconds) секунд
	app.secondsChan = make(chan int, app.logUpdateSeconds)
	go func() {
		app.updateLogBackground(app.secondsChan, false)
	}()

	// Горутина для отслеживания изменений размера окна и его перерисовки
	go func() {
		app.updateWindowSize(1)
	}()

	// Запус GUI
	if err := g.MainLoop(); err != nil && !errors.Is(err, gocui.ErrQuit) {
		log.Panicln(err)
	}
}

func main() {
	runGoCui(false)
}

// Структура интерфейса окон GUI
func (app *App) layout(g *gocui.Gui) error {
	maxX, maxY := g.Size()                // получаем текущий размер интерфейса терминала (ширина, высота)
	leftPanelWidth := maxX / 4            // ширина левой колонки
	inputHeight := 3                      // высота поля ввода для фильтрации список
	availableHeight := maxY - inputHeight // общая высота всех трех окон слева
	panelHeight := availableHeight / 3    // высота каждого окна

	// Поле ввода для фильтрации списков
	if v, err := g.SetView("filterList", 0, 0, leftPanelWidth-1, inputHeight-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		v.Title = "Filtering lists"
		v.Editable = true
		v.Wrap = true
		// Первое выбранное окно при запуске, по этому выделяем зеленым цветом
		v.FrameColor = app.selectedFrameColor // Цвет границы окна
		v.TitleColor = app.selectedTitleColor // Цвет заголовка окна
		v.Editor = app.createFilterEditor("lists")
	}

	// Окно для отображения списка доступных журналов (UNIT)
	// Размеры окна: заголовок, отступ слева, отступ сверху, ширина, высота, 5-й параметр из форка для продолжение окна (2)
	if v, err := g.SetView("services", 0, inputHeight, leftPanelWidth-1, inputHeight+panelHeight-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		// Определяем заголовок панели в зависимости от выбранного журнала в конфигурации по умолчанию
		switch app.selectUnits {
		case "systemUnits":
			v.Title = " < System units (0) > "
		case "userUnits":
			v.Title = " < User units (0) > "
		case "systemJournals":
			v.Title = " < System journals (0) > "
		case "kernelBoot":
			v.Title = " < Kernel boot (0) > "
		case "auditd":
			v.Title = " < Audit rules keys (0) > "
		}
		v.Highlight = true  // выделение активного элемента в списке
		v.Wrap = false      // отключаем перенос строк
		v.Autoscroll = true // включаем автопрокрутку
		// Цвет границ и заголовка окна из конфигурации по умолчанию при загрузке интерфейса
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		// Цветовая схема из форка awesome-gocui/gocui
		v.SelFgColor = app.selectedForegroundColor // Цвет текста при выборе в списке
		v.SelBgColor = app.selectedBackgroundColor // Цвет фона при выборе в списке
		app.updateServicesList()                   // выводим список журналов в это окно
	}

	// Окно для списка логов из файловой системы
	if v, err := g.SetView("varLogs", 0, inputHeight+panelHeight, leftPanelWidth-1, inputHeight+2*panelHeight-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		switch app.selectPath {
		case "varlog":
			v.Title = " < System var logs (0) > "
		case "customPath":
			v.Title = " < Custom path - " + app.customPath + " (0) > "
		case "descriptor":
			v.Title = " < Process descriptor logs (0) > "
		}
		v.Highlight = true
		v.Wrap = false
		v.Autoscroll = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		v.SelFgColor = app.selectedForegroundColor
		v.SelBgColor = app.selectedBackgroundColor
		app.updateLogsList()
	}

	// Окно для списка контейнеров Docker и Podman
	// В maxY -2 для статуса
	if v, err := g.SetView("docker", 0, inputHeight+2*panelHeight, leftPanelWidth-1, maxY-1-2, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		switch app.selectContainerizationSystem {
		case "docker":
			v.Title = " < Docker containers (0) > "
		case "compose":
			v.Title = " < Compose stacks (0) > "
		case "podman":
			v.Title = " < Podman containers (0) > "
		case "kubernetes":
			v.Title = " < Kubernetes pods (0) > "
		}
		v.Highlight = true
		v.Wrap = false
		v.Autoscroll = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		v.SelFgColor = app.selectedForegroundColor
		v.SelBgColor = app.selectedBackgroundColor
	}

	// Окно ввода текста для фильтрации
	if v, err := g.SetView("filter", leftPanelWidth+1, 0, maxX-1, 2, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		v.Title = "Filter (Exact)"
		v.Editable = true                         // включить окно редактируемым для ввода текста
		v.Editor = app.createFilterEditor("logs") // редактор для обработки ввода
		v.Wrap = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
	}

	// Интерфейс скролла в окне вывода лога (maxX-3 ширина окна - отступ слева)
	if v, err := g.SetView("scrollLogs", maxX-3, 3, maxX-1, maxY-1-2, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		v.Wrap = true
		v.Autoscroll = false
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		// Постоянный цвет стрелочек в окне скролла
		v.FgColor = app.selectedBackgroundColor
		// Заполняем окно стрелками
		_, viewHeight := v.Size()
		_, _ = fmt.Fprintln(v, "▲")
		for i := 1; i < viewHeight-1; i++ {
			_, _ = fmt.Fprintln(v, " ")
		}
		_, _ = fmt.Fprintln(v, "▼")
	}

	// Окно для вывода записей выбранного журнала (maxX-2 для отступа скролла и 8 для продолжения углов)
	logs, err := g.SetView("logs", leftPanelWidth+1, 3, maxX-1-2, maxY-1-2, 8)
	if err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		logs.Wrap = app.wrapSupport
		logs.Autoscroll = false
		logs.FrameColor = app.frameColor
		logs.TitleColor = app.titleColor
		logs.Subtitle = "[ ]"
	}
	app.logStateMutex.Lock()
	title, started := app.logsTitle, app.logStarted
	app.logStateMutex.Unlock()
	logs.Title = logViewTitle(title, started, time.Now())

	// Окно статуса внизу интерфейса (вместо Subtitle)
	if v, err := g.SetView("status", -1, maxY-3, maxX, maxY, 8); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return err
		}
		v.Frame = false // Отключаем рамку для статуса
		v.BgColor = app.backgroundColor
		v.FgColor = app.foregroundColor
		app.renderStatus(v)
	}

	// Включение курсора в режиме фильтра и отключение в остальных окнах
	currentView := g.CurrentView()
	if currentView != nil && (currentView.Name() == "filter" || currentView.Name() == "filterList" || currentView.Name() == "sinceFilter" || currentView.Name() == "untilFilter") {
		g.Cursor = true
	} else {
		g.Cursor = false
	}

	return nil
}

// ---------------------------------------- systemd/journald/auditd ----------------------------------------

// Функция для удаления ANSI-символов покраски
func removeANSI(input string) string {
	return ansiEscape.ReplaceAllString(input, "")
}

// Функция для извлечения даты из строки для списка загрузок ядра
func parseDateFromName(name string) time.Time {
	cleanName := removeANSI(name)
	dateFormat := "02.01.2006 15:04:05"
	// Извлекаем дату, начиная с 22-го символа (после дефиса)
	if len(cleanName) < 22 {
		return time.Time{}
	}
	parsedDate, _ := time.Parse(dateFormat, cleanName[22:])
	return parsedDate
}

// Функция для загрузки списка журналов служб или загрузок системы из journald с помощью journalctl
func (app *App) loadServices(journalName string) {
	app.journals = nil
	// Проверка, что в системе установлена и поддерживается утилита journalctl
	checkJournald := app.command(
		"Checking journalctl installation",
		context.TODO(),
		"journalctl", "--version",
	)
	// Проверяем на ошибки (очищаем список служб, отключаем курсор и выводим ошибку)
	_, err := checkJournald.Output()
	if err != nil && !app.testMode {
		vError, _ := app.gui.View("services")
		vError.Clear()
		app.journalListFrameColor = app.errorColor
		vError.FrameColor = app.journalListFrameColor
		vError.Highlight = false
		_, _ = fmt.Fprintln(vError, "\033[31msystemd-journald not supported\033[0m")
		return
	}
	if err != nil && app.testMode {
		log.Print("Error: systemd-journald not supported")
	}
	switch journalName {
	// Unit list from systemd
	case "systemUnits", "userUnits":
		app.journals = append(app.journals, Journal{
			name:    "_all",
			boot_id: "_all",
		})
		// (1) Получаем список всех юнитов со статусом работы через systemctl в формате JSON
		var unitsList *appCommand
		var unitTypeFlag = "--type=" + app.unitType // "service,timer,scope,socket,mount" (default: service)
		logSource := "Loading system unit list from systemd"
		if journalName != "systemUnits" {
			logSource = "Loading user unit list from systemd"
		}
		if journalName == "systemUnits" {
			unitsList = app.command(
				logSource,
				context.TODO(),
				"systemctl", "list-units", "--all", unitTypeFlag, "--no-legend", "--no-pager", "--output=json",
			)
		} else {
			unitsList = app.command(
				logSource,
				context.TODO(),
				"systemctl", "--user", "list-units", "--all", unitTypeFlag, "--no-legend", "--no-pager", "--output=json",
			)
		}
		output, err := unitsList.Output()
		if !app.testMode {
			if err != nil {
				vError, _ := app.gui.View("services")
				vError.Clear()
				app.journalListFrameColor = app.errorColor
				vError.FrameColor = app.journalListFrameColor
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31mAccess denied in systemd via systemctl\033[0m")
				return
			}
			v, _ := app.gui.View("services")
			app.journalListFrameColor = app.frameColor
			if v.FrameColor != app.frameColor {
				v.FrameColor = app.selectedFrameColor
			}
			v.Highlight = true
		}
		if err != nil && app.testMode {
			log.Print("Error: access denied in systemd via systemctl")
		}
		// Чтение данных в формате JSON
		var units []map[string]any
		err = json.Unmarshal(output, &units)
		// Если ошибка JSON, создаем массив вручную
		if err != nil {
			lines := strings.SplitSeq(string(output), "\n")
			for line := range lines {
				// Разбиваем строку на поля (эквивалентно: awk '{print $1,$2,$3,$4}')
				fields := strings.Fields(line)
				// Пропускаем строки с недостаточным количеством полей
				if len(fields) < 4 {
					continue
				}
				// Заполняем временный массив из строки
				unit := map[string]any{
					"unit":   fields[0],
					"load":   fields[1],
					"active": fields[2],
					"sub":    fields[3],
				}
				// Добавляем временный массив строки в основной массив
				units = append(units, unit)
			}
		}
		// (2) Получаем список всех юнит-файлов для извлечения статуса автозагрузки и отключенных сервисов
		unitFilesList := app.command(
			logSource,
			context.TODO(),
			"systemctl", "list-unit-files", unitTypeFlag, "--all", "--no-legend", "--no-pager", "--output=json", "--state=enabled,disabled",
		)
		output, _ = unitFilesList.Output()
		var unitFiles []map[string]any
		err = json.Unmarshal(output, &unitFiles)
		if err != nil {
			lines := strings.SplitSeq(string(output), "\n")
			for line := range lines {
				fields := strings.Fields(line)
				if len(fields) < 3 {
					continue
				}
				unit := map[string]any{
					"unit_file": fields[0],
					"state":     fields[1],
					"preset":    fields[2], // предустановленное состояние, при установке пакета
				}
				unitFiles = append(unitFiles, unit)
			}
		}
		serviceMap := make(map[string]bool)
		// Анализ статуса
		for _, unit := range units {
			unitName, _ := unit["unit"].(string)
			// Состояние выполнения
			// serviceStatus, _ := unit["active"].(string)
			// Детализированное состояние
			serviceSubStatus, _ := unit["sub"].(string)
			switch serviceSubStatus {
			case "running", "mounted", "listening", "waiting":
				serviceSubStatus = "\033[32m" + serviceSubStatus + "\033[0m"
			case "dead", "failed":
				serviceSubStatus = "\033[31m" + serviceSubStatus + "\033[0m"
			default:
				serviceSubStatus = "\033[33m" + serviceSubStatus + "\033[0m"
			}
			// Добавляем статус состояние чтение конфигурации, только если была ошибка загрузки юнита в память
			serviceLoadStatus, _ := unit["load"].(string)
			if serviceLoadStatus != "loaded" {
				serviceSubStatus = serviceSubStatus + "/" + "\033[33m" + serviceLoadStatus + "\033[0m"
			}
			// (3) Добавляем статус автозагрузки (symlink в директорию /usr/lib/systemd/system)
			for i, unitFile := range unitFiles {
				if unitFileName, ok := unitFile["unit_file"].(string); ok && unitFileName == unitName {
					unitFileState, ok := unitFile["state"].(string)
					if ok {
						if unitFileState == "disabled" {
							serviceSubStatus = serviceSubStatus + "/" + "\033[31m" + unitFileState + "\033[0m"
						} else {
							serviceSubStatus = serviceSubStatus + "/" + "\033[32m" + unitFileState + "\033[0m"
						}
						// Удаляем найденный сервис из массива юнит файлов (list-unit-files)
						unitFiles = append(unitFiles[:i], unitFiles[i+1:]...)
					}
				}
			}
			name := "[" + serviceSubStatus + "] " + unitName
			bootID := unitName
			// Уникальный ключ для проверки
			uniqueKey := name + ":" + bootID
			if !serviceMap[uniqueKey] {
				serviceMap[uniqueKey] = true
				// Добавление записи в массив
				app.journals = append(app.journals, Journal{
					name:    name,
					boot_id: bootID,
				})
			}
		}
		// (4) Добавляем выключенные сервисы, которые присутствуют в list-unit-files и отсутствуют в list-units
		for _, unitFile := range unitFiles {
			unitFileName, okName := unitFile["unit_file"].(string)
			unitFileState, okState := unitFile["state"].(string)
			if okName && okState {
				var unitName string
				if unitFileState == "enabled" {
					unitName = "[" + "\033[31m" + "dead" + "\033[0m" + "/" + "\033[32m" + unitFileState + "\033[0m" + "] " + unitFileName
				} else {
					unitName = "[" + "\033[31m" + "dead" + "\033[0m" + "/" + "\033[31m" + unitFileState + "\033[0m" + "] " + unitFileName
				}
				app.journals = append(app.journals, Journal{
					name:    unitName,
					boot_id: unitFileName,
				})
			}
		}
	// System journals from journald
	case "systemJournals":
		app.journals = append(app.journals, Journal{
			name:    "_all",
			boot_id: "_all",
		})
		// journalctl -n 1 -o json | jq keys
		var fieldFlag = "--field=" + app.journalField // SYSLOG_IDENTIFIER/_UID/_PID/_COMM/_EXE/_CMDLINE
		cmd := app.command(
			"Loading system journal list",
			context.TODO(),
			"journalctl", "--no-pager", fieldFlag,
		)
		output, err := cmd.Output()
		if !app.testMode {
			if err != nil {
				vError, _ := app.gui.View("services")
				vError.Clear()
				app.journalListFrameColor = app.errorColor
				vError.FrameColor = app.journalListFrameColor
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31mError getting journals by "+app.journalField+" field from journald\033[0m")
				return
			} else {
				vError, _ := app.gui.View("services")
				app.journalListFrameColor = app.frameColor
				if vError.FrameColor != app.frameColor {
					vError.FrameColor = app.selectedFrameColor
				}
				vError.Highlight = true
			}
		}
		if err != nil && app.testMode {
			log.Print("Error: getting journals by " + app.journalField + " field from journald")
		}
		// Создаем массив (хеш-таблица с доступом по ключу) для уникальных имен
		journalMap := make(map[string]bool)
		scanner := bufio.NewScanner(strings.NewReader(string(output)))
		for scanner.Scan() {
			journalName := strings.TrimSpace(scanner.Text())
			if journalName != "" && !journalMap[journalName] {
				journalMap[journalName] = true
				app.journals = append(app.journals, Journal{
					name:    journalName,
					boot_id: "",
				})
			}
		}
		// Сортируем список по алфавиту
		sort.Slice(app.journals, func(i, j int) bool {
			return app.journals[i].name < app.journals[j].name
		})
	// Kernel boot list from journald
	case "kernelBoot":
		// Получаем список загрузок системы
		cmd := app.command(
			"Loading system boot list",
			context.TODO(),
			"journalctl", "--list-boots", "-o", "json",
		)
		bootOutput, err := cmd.Output()
		if !app.testMode {
			if err != nil {
				vError, _ := app.gui.View("services")
				vError.Clear()
				app.journalListFrameColor = app.errorColor
				vError.FrameColor = app.journalListFrameColor
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31mError getting boot information from journald\033[0m")
				return
			} else {
				vError, _ := app.gui.View("services")
				app.journalListFrameColor = app.frameColor
				if vError.FrameColor != app.frameColor {
					vError.FrameColor = app.selectedFrameColor
				}
				vError.Highlight = true
			}
		}
		if err != nil && app.testMode {
			log.Print("Error: getting boot information from journald")
		}
		// Структура для парсинга JSON
		type BootInfo struct {
			BootID     string `json:"boot_id"`
			FirstEntry int64  `json:"first_entry"`
			LastEntry  int64  `json:"last_entry"`
		}
		var bootRecords []BootInfo
		err = json.Unmarshal(bootOutput, &bootRecords)
		// Если JSON невалидный или режим тестирования (Ubuntu 20.04 не поддерживает вывод в формате json)
		if err != nil || app.testMode {
			// Парсим вывод построчно
			lines := strings.SplitSeq(string(bootOutput), "\n")
			for line := range lines {
				// Разбиваем строку на массив
				wordsArray := strings.Fields(line)
				// 0 d914ebeb67c6428a87f9cfe3861c295d Mon 2024-11-25 12:15:07 MSK—Mon 2024-11-25 18:34:53 MSK
				if len(wordsArray) >= 8 {
					bootId := wordsArray[1]
					// Забираем дату, проверяем и изменяем формат
					var parseDate []string
					var bootDate string
					parseDate = strings.Split(wordsArray[3], "-")
					if len(parseDate) == 3 {
						bootDate = fmt.Sprintf("%s.%s.%s", parseDate[2], parseDate[1], parseDate[0])
					} else {
						continue
					}
					var stopDate string
					parseDate = strings.Split(wordsArray[6], "-")
					if len(parseDate) == 3 {
						stopDate = fmt.Sprintf("%s.%s.%s", parseDate[2], parseDate[1], parseDate[0])
					} else {
						continue
					}
					// Заполняем массив
					bootDateTime := bootDate + " " + wordsArray[4]
					stopDateTime := stopDate + " " + wordsArray[7]
					app.journals = append(app.journals, Journal{
						name:    fmt.Sprintf("\033[34m%s\033[0m - \033[34m%s\033[0m", bootDateTime, stopDateTime),
						boot_id: bootId,
					})
				}
			}
		}
		if err == nil {
			// Очищаем массив, если он был заполнен в режиме тестирования
			app.journals = []Journal{}
			// Добавляем информацию о загрузках в app.journals
			for _, bootRecord := range bootRecords {
				// Преобразуем наносекунды в секунды
				firstEntryTime := time.Unix(bootRecord.FirstEntry/1000000, bootRecord.FirstEntry%1000000)
				lastEntryTime := time.Unix(bootRecord.LastEntry/1000000, bootRecord.LastEntry%1000000)
				// Форматируем строку в формате "DD.MM.YYYY HH:MM:SS"
				const dateFormat = "02.01.2006 15:04:05"
				name := fmt.Sprintf("\033[34m%s\033[0m - \033[34m%s\033[0m", firstEntryTime.Format(dateFormat), lastEntryTime.Format(dateFormat))
				// Добавляем в массив
				app.journals = append(app.journals, Journal{
					name:    name,
					boot_id: bootRecord.BootID,
				})
			}
		}
		// Сортируем по второй дате
		sort.Slice(app.journals, func(i, j int) bool {
			date1 := parseDateFromName(app.journals[i].name)
			date2 := parseDateFromName(app.journals[j].name)
			// Сравниваем по второй дате в обратном порядке (After для сортировки по убыванию)
			return date1.After(date2)
		})
	// Audit rules keys from auditd
	case "auditd":
		// Получаем список правил
		cmd := app.command(
			"Loading audit rules keys",
			context.TODO(),
			"auditctl", "-l",
		)
		output, err := cmd.Output()
		// Проверяем, что auditd установлен и на ошибку доступа
		if !app.testMode {
			if err != nil {
				var errorText string
				if err.Error() == "exit status 4" {
					errorText = "Access denied in auditd via auditctl (root only)"
				} else {
					errorText = "Auditd not installed"
				}
				vError, _ := app.gui.View("services")
				vError.Clear()
				app.journalListFrameColor = app.errorColor
				vError.FrameColor = app.journalListFrameColor
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31m"+errorText+"\033[0m")
				return
			}
			v, _ := app.gui.View("services")
			app.journalListFrameColor = app.frameColor
			if v.FrameColor != app.frameColor {
				v.FrameColor = app.selectedFrameColor
			}
			v.Highlight = true
		}
		if err != nil && app.testMode {
			if strings.Contains(err.Error(), "root to run") {
				log.Print("Access denied in auditd via auditctl (root only)")
			} else {
				log.Print("Auditd not installed")
			}
		}
		// Заполняем список всех уникальный ключей
		keysMap := make(map[string]bool)
		scanner := bufio.NewScanner(strings.NewReader(string(output)))
		for scanner.Scan() {
			rule := scanner.Text()
			if strings.Contains(rule, "-k ") {
				// Разбиваем строку правила на 2 части (split) до ключа
				rulePart := strings.Split(rule, "-k ")
				if len(rulePart) > 1 {
					// Разбиваем на слова (fields) из второй части правила после ключа и извлекаем первое слово
					ruleFields := strings.Fields(rulePart[1])
					if len(ruleFields) == 0 {
						continue
					}
					keyPart := ruleFields[0]
					if !keysMap[keyPart] {
						keysMap[keyPart] = true
						app.journals = append(app.journals, Journal{
							name:    keyPart,
							boot_id: keyPart,
						})
					}
				}
			}
		}
	}
	if !app.testMode {
		// Сохраняем неотфильтрованный список
		app.journalsNotFilter = app.journals
		// Применяем фильтр при загрузки и обновляем список служб в интерфейсе через updateServicesList() внутри функции
		app.applyFilterList()
	}
}

// Функция для загрузки списка всех журналов событий Windows через wevtapi
func (app *App) loadWinEvents() {
	app.debugStartTime = time.Now()
	app.journals = nil
	channels, err := wevtapi.ListChannels()
	if err != nil {
		if app.logging {
			slog.Warn("Error Windows Event list via wevtapi", "error", err)
		}
		return
	}
	// Заполняем список журналов
	for _, channel := range channels {
		// Фильтруем пустые журналы
		if channel.RecordCount == 0 {
			continue
		}
		LogName := channel.Name
		RecordCountString := strconv.FormatUint(channel.RecordCount, 10)
		// Удаляем префикс
		LogView := strings.TrimPrefix(LogName, "Microsoft-Windows-")
		// Разбивает строку на 2 части для покраски
		LogViewSplit := strings.SplitN(LogView, "/", 2)
		if len(LogViewSplit) == 2 {
			LogView = "\033[36m" + LogViewSplit[0] + "\033[0m" + " " + "\033[34m" + LogViewSplit[1] + "\033[0m"
		} else {
			LogView = "\033[36m" + LogView + "\033[0m"
		}
		LogView = LogView + " (" + RecordCountString + ")"
		app.journals = append(app.journals, Journal{
			name:    LogView,
			boot_id: LogName,
		})
	}
	if !app.testMode {
		app.journalsNotFilter = app.journals
		app.applyFilterList()
	}
}

// Функция для обновления окна со списком служб
func (app *App) updateServicesList() {
	// Выбираем окно для заполнения в зависимости от используемого журнала
	v, err := app.gui.View("services")
	if err != nil {
		return
	}
	// Очищаем окно
	v.Clear()
	// Вычисляем конечную позицию видимой области (стартовая позиция + максимальное количество видимых строк)
	visibleEnd := min(app.startServices+app.maxVisibleServices, len(app.journals))
	// Отображаем только элементы в пределах видимой области
	for i := app.startServices; i < visibleEnd; i++ {
		_, _ = fmt.Fprintln(v, app.journals[i].name)
	}
}

// Функция для перемещения по списку журналов вниз
func (app *App) nextService(v *gocui.View, step int) error {
	// Обновляем текущее количество видимых строк в терминале (-1 заголовок)
	_, viewHeight := v.Size()
	app.maxVisibleServices = viewHeight
	// Если список журналов пустой, ничего не делаем
	if len(app.journals) == 0 {
		return nil
	}
	// Переходим к следующему, если текущий выбранный журнал не последний
	if app.selectedJournal < len(app.journals)-1 {
		// Увеличиваем индекс выбранного журнала
		app.selectedJournal += step
		// Проверяем, чтобы не выйти за пределы списка
		if app.selectedJournal >= len(app.journals) {
			app.selectedJournal = len(app.journals) - 1
		}
		// Проверяем, вышли ли за пределы видимой области (увеличиваем стартовую позицию видимости, только если дошли до 0 + maxVisibleServices)
		if app.selectedJournal >= app.startServices+app.maxVisibleServices {
			// Сдвигаем видимую область вниз
			app.startServices += step
			// Проверяем, чтобы не выйти за пределы списка
			if app.startServices > len(app.journals)-app.maxVisibleServices {
				app.startServices = len(app.journals) - app.maxVisibleServices
			}
			// Обновляем отображение списка служб
			app.updateServicesList()
		}
		// Если сдвинули видимую область, корректируем индекс для смещения курсора в интерфейсе
		if app.selectedJournal < app.startServices+app.maxVisibleServices {
			// Выбираем журнал по скорректированному индексу
			return app.selectServiceByIndex(app.selectedJournal - app.startServices)
		}
	}
	return nil
}

// Функция для перемещения по списку журналов вверх
func (app *App) prevService(v *gocui.View, step int) error {
	_, viewHeight := v.Size()
	app.maxVisibleServices = viewHeight
	if len(app.journals) == 0 {
		return nil
	}
	// Переходим к предыдущему, если текущий выбранный журнал не первый
	if app.selectedJournal > 0 {
		app.selectedJournal -= step
		// Если ушли в минус (за начало журнала), приводим к нулю
		if app.selectedJournal < 0 {
			app.selectedJournal = 0
		}
		// Проверяем, вышли ли за пределы видимой области
		if app.selectedJournal < app.startServices {
			app.startServices -= step
			if app.startServices < 0 {
				app.startServices = 0
			}
			app.updateServicesList()
		}
		if app.selectedJournal >= app.startServices {
			return app.selectServiceByIndex(app.selectedJournal - app.startServices)
		}
	}
	return nil
}

// Функция для визуального выбора журнала по индексу (смещение курсора выделения)
func (app *App) selectServiceByIndex(index int) error {
	// Получаем доступ к представлению списка служб
	v, err := app.gui.View("services")
	if err != nil {
		return err
	}
	// Обновляем счетчик в заголовке
	re := regexp.MustCompile(`\s\(.+\) >`)
	updateTitle := " (0) >"
	if len(app.journals) != 0 {
		updateTitle = " (" + strconv.Itoa(app.selectedJournal+1) + "/" + strconv.Itoa(len(app.journals)) + ") >"
	}
	v.Title = re.ReplaceAllString(v.Title, updateTitle)
	// Устанавливаем курсор на нужный индекс (строку)
	// Первый столбец (0), индекс строки
	if err := v.SetCursor(0, index); err != nil {
		return nil
	}
	return nil
}

// Функция для выбора журнала в списке сервисов по нажатию Enter
func (app *App) selectService(g *gocui.Gui, v *gocui.View) error {
	// Проверка, что есть доступ к представлению и список журналов не пустой
	if v == nil || len(app.journals) == 0 {
		return nil
	}
	// Получаем текущую позицию курсора
	_, cy := v.Cursor()
	// Читаем строку, на которой находится курсор
	line, err := v.Line(cy)
	if err != nil {
		return err
	}
	// Фиксируем состояние до запуска горутины, чтобы избежать гонки с основным циклом
	app.updateFile = true
	app.lastWindow = "services"
	app.lastSelected = strings.TrimSpace(line)
	// Загружаем журналы выбранной службы, обрезая пробелы в названии
	app.loadLogAsync(func() {
		app.loadJournalLogs(strings.TrimSpace(line), true)
	})
	return nil
}

// Последовательная асинхронная загрузка журнала при ручном выборе
func (app *App) loadLogAsync(load func()) {
	go func() {
		app.logLoadMutex.Lock()
		defer app.logLoadMutex.Unlock()
		app.loadWithSpinner(load)
	}()
}

// Асинхронная загрузка для фонового обновления без ожидания текущей загрузки
func (app *App) tryLoadLogAsync(load func()) {
	go func() {
		if !app.logLoadMutex.TryLock() {
			return
		}
		defer app.logLoadMutex.Unlock()
		app.loadWithSpinner(load)
	}()
}

const logSpinnerInterval = 150 * time.Millisecond

func logViewTitle(title string, started, now time.Time) string {
	const frames = `|/-\`
	if !started.IsZero() {
		if tick := int(now.Sub(started) / logSpinnerInterval); tick > 0 {
			return fmt.Sprintf("Logs: Loading %c", frames[(tick-1)%len(frames)])
		}
	}
	if title == "" {
		return "Logs"
	}
	return title
}

func (app *App) loadWithSpinner(load func()) {
	if app.testMode || app.gui == nil {
		load()
		return
	}

	app.logStateMutex.Lock()
	app.logStarted = time.Now()
	app.logStateMutex.Unlock()

	redraw := func() {
		app.gui.Update(func(*gocui.Gui) error { return nil })
	}
	ticker := time.NewTicker(logSpinnerInterval)
	done := make(chan struct{})
	defer func() {
		ticker.Stop()
		close(done)
		app.logStateMutex.Lock()
		app.logStarted = time.Time{}
		app.logStateMutex.Unlock()
		redraw()
	}()
	go func() {
		for {
			select {
			case <-ticker.C:
				redraw()
			case <-done:
				return
			}
		}
	}()
	load()
}

// Функция для загрузки записей журнала выбранной службы через journalctl
// Второй параметр для обнолвения позиции делимитра нового вывода лога а также сброса автоскролл
func (app *App) loadJournalLogs(serviceName string, newUpdate bool) {
	// Сбрасываем последнюю используемую систему контейнеризации (ошибка при покраске после compose)
	app.logStateMutex.Lock()
	app.lastContainerizationSystem = ""
	app.logStateMutex.Unlock()
	if serviceName == "" {
		return
	}
	app.debugStartTime = time.Now()
	var output []byte
	var err error
	selectUnits := app.selectUnits
	if newUpdate {
		app.lastSelectUnits = app.selectUnits
	} else {
		selectUnits = app.lastSelectUnits
	}
	// Обновляем статус в окне лога с префиксом названия списка (источника) и загружаемого журнала
	if !app.testMode {
		v, err := app.gui.View("logs")
		serviceWithoutStatus := serviceName
		serviceNameSplit := strings.Split(serviceWithoutStatus, "] ")
		if len(serviceNameSplit) == 2 && len(serviceNameSplit[1]) > 0 {
			serviceWithoutStatus = serviceNameSplit[1]
		}
		if err == nil {
			sourceName := selectUnits
			if app.getOS == "windows" {
				sourceName = "Windows Events"
			}
			v.Subtitle = "[ " + sourceName + "/" + serviceWithoutStatus + " ]"
		}
	}
	switch {
	// Читаем журналы Windows
	case app.getOS == "windows":
		if !app.updateFile {
			return
		}
		// Отключаем чтение в горутине
		app.updateFile = false
		// Извлекаем полное имя события
		var eventName string
		for _, journal := range app.journals {
			journalBootName := removeANSI(journal.name)
			if journalBootName == serviceName {
				eventName = journal.boot_id
				break
			}
		}
		output, err = app.loadWinEventLog(eventName)
		if err != nil && !app.testMode {
			app.logStateMutex.Lock()
			app.currentLogLines = []string{}
			app.filteredLogLines = []string{}
			app.logStateMutex.Unlock()
			v, _ := app.gui.View("logs")
			v.Clear()
			_, _ = fmt.Fprintln(v, "\033[31mError reading Windows event log:", eventName, err, "\033[0m")
			return
		}
		if err != nil && app.testMode {
			log.Print("Error: reading Windows event log. ", err)
		}
		if len(output) == 0 && !app.testMode {
			v, _ := app.gui.View("logs")
			v.Clear()
			return
		}
		if len(output) == 0 && app.testMode {
			app.logStateMutex.Lock()
			app.currentLogLines = []string{}
			app.logStateMutex.Unlock()
			return
		}
	// Читаем лог выбранного по ключу журнала аудита
	case selectUnits == "auditd":
		if newUpdate {
			app.lastBootId = serviceName
		} else {
			serviceName = app.lastBootId
		}
		cmd := app.command(
			"Reading audit logs",
			context.TODO(),
			"ausearch", "-k", serviceName, "--format", "interpret",
		)
		output, err = cmd.Output()
		if err != nil && !app.testMode {
			v, _ := app.gui.View("logs")
			v.Clear()
			_, _ = fmt.Fprintln(v, "\033[31mError getting auditd logs:", err, "\033[0m")
			return
		}
		if err != nil && app.testMode {
			log.Print("Error: getting auditd logs. ", err)
		}
	// Читаем лог ядра загрузки системы
	case selectUnits == "kernelBoot":
		// Извлекаем id журнала из названия
		var boot_id string
		for _, journal := range app.journals {
			journalBootName := removeANSI(journal.name)
			if journalBootName == serviceName {
				boot_id = journal.boot_id
				break
			}
		}
		// Сохраняем название для обновления вывода журнала при фильтрации списков
		if newUpdate {
			app.lastBootId = boot_id
		} else {
			boot_id = app.lastBootId
		}
		cmd := app.command(
			"Reading system boot logs",
			context.TODO(),
			"journalctl", "-k", "-b", boot_id, "--no-pager", "-n", app.logViewCount,
		)
		output, err = cmd.Output()
		if err != nil && !app.testMode {
			v, _ := app.gui.View("logs")
			v.Clear()
			_, _ = fmt.Fprintln(v, "\033[31mError getting kernal logs:", err, "\033[0m")
			return
		}
		if err != nil && app.testMode {
			log.Print("Error: getting kernal logs. ", err)
		}
	// Загрузка журналов для юнитов systemd (--unit=UNIT) и системных журналов с фильтрацией (--field=FIELD)
	default:
		// Удаляем статусы сервисов из навзания
		serviceNameNew := strings.Split(serviceName, "] ")
		if len(serviceNameNew) >= 2 {
			serviceName = serviceNameNew[1]
		}
		var cmd *appCommand
		args := app.buildJournaldArgs(selectUnits, serviceName)
		logSource := "Reading journal logs"
		switch app.selectUnits {
		case "systemUnits":
			logSource = "Reading system unit logs"
		case "userUnits":
			logSource = "Reading user unit logs"
		}
		// Проверяем режим работы и формируем команду для выполнения
		cmd = app.command(
			logSource,
			context.TODO(),
			"journalctl", args...,
		)
		output, err = cmd.Output()
		if err != nil && !app.testMode {
			v, _ := app.gui.View("logs")
			v.Clear()
			_, _ = fmt.Fprintln(v, "\033[31mError getting journald logs:", err, "\033[0m")
			return
		}
		if err != nil && app.testMode {
			log.Print("Error: getting journald logs.", err)
		}
	}
	// Сохраняем строки журнала в массив
	app.logStateMutex.Lock()
	app.currentLogLines = strings.Split(string(output), "\n")
	if !app.testMode {
		app.updateDelimiter(newUpdate)
		// Очищаем поле ввода для фильтрации, что бы не применять фильтрацию к новому журналу
		// app.filterText = ""
		// Актуализируем время, затраченное на чтение журнала
		app.updateDebugLoadTime()
		// Применяем текущий фильтр к записям для обновления вывода
		app.applyFilterLocked(false)
	}
	app.logStateMutex.Unlock()
}

// Собираем аргументы для команды journalctl
func (app *App) buildJournaldArgs(selectUnits, serviceName string) []string {
	// #34 Используем массив для формирования аргументов команды
	var args []string
	// #46 Добавляем аргумент для пользовательских журналов
	if selectUnits == "userUnits" {
		args = append(args, "--user")
	}
	// Фильтрация по юниту (unit)
	if serviceName != "_all" && selectUnits != "systemJournals" {
		args = append(args, "--unit="+serviceName)
	}
	// Фильтрация по полю (field)
	if serviceName != "_all" && selectUnits == "systemJournals" {
		args = append(args, app.journalField+"="+serviceName)
	}
	// Фильтрация по порядковому номеру загрузки системы (boot period)
	args = append(args, "--boot="+app.journalBootPeriod)
	// Фильтрация по приоритету
	args = append(args, "--priority="+app.journalPriority)
	// Добавляем базовые аргументы
	args = append(args, "--no-pager")
	args = append(args, "--lines="+app.logViewCount)
	// Добавляем аргументы для фильтрации по времени
	if app.sinceDateFilterMode {
		args = append(args, "--since", app.sinceFilterText)
	}
	if app.untilDateFilterMode {
		args = append(args, "--until", app.untilFilterText)
	}
	return args
}

// ---------------------------------------- Windows Events ----------------------------------------

// Переводим дату Since в UTC для фильтрации Windows Events с помощью XPath
func (app *App) winEventDateFilter(date string) string {
	parsed, err := time.Parse(time.RFC3339, date+"T00:00:00"+app.timezoneFilter)
	if err != nil {
		return ""
	}
	return parsed.UTC().Format("2006-01-02T15:04:05.0000000Z")
}

// Читаем и парсим события Windows через wevtapi (#104)
func (app *App) loadWinEventLog(eventName string) ([]byte, error) {
	app.logStateMutex.Lock()
	app.lastContainerizationSystem = ""
	app.logStateMutex.Unlock()
	if eventName == "" {
		return []byte(""), nil
	}
	limit, err := strconv.Atoi(app.logViewCount)
	if err != nil || limit <= 0 {
		limit = 10000
	}
	minLevel, maxLevel := winEventLevelRange(app.journalPriority)
	since := ""
	if app.sinceDateFilterMode {
		since = app.winEventDateFilter(app.sinceFilterText)
	}
	events, err := wevtapi.ReadChannel(eventName, limit, minLevel, maxLevel, since)
	if err != nil {
		if app.logging {
			slog.Warn("Error reading windows event log via wevtapi", "error", err)
		}
		return nil, err
	}
	eventMessage := make([]string, 0, len(events))
	for _, event := range events {
		eventMessage = append(eventMessage, formatWinEventNative(event))
	}
	return []byte(strings.Join(eventMessage, "\n")), nil
}

// Форматируем событие, полученное через нативный wevtapi
func formatWinEventNative(event wevtapi.Event) string {
	dateTime := formatWinEventTime(event.SystemTime)
	level := event.LevelName
	if level == "" {
		level = winEventLevelName(event.Level)
	}
	message := event.Message
	if message == "" {
		message = strings.Join(event.Data, " | ")
	}
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	if message == "" {
		return fmt.Sprintf("%s %s (%d)", dateTime, level, event.EventID)
	}
	return fmt.Sprintf("%s %s (%d): %s", dateTime, level, event.EventID, message)
}

// Форматируем время события в локальное время
func formatWinEventTime(systemTime string) string {
	if parsedTime, err := time.Parse(time.RFC3339Nano, systemTime); err == nil {
		return parsedTime.Local().Format("02.01.2006 15:04:05")
	}
	return systemTime
}

// Преобразует приоритет journald в диапазон уровней Windows
func winEventLevelRange(priority string) (minLevel, maxLevel int) {
	switch priority {
	case "info", "notice":
		return 0, 4
	case "warning":
		return 1, 3
	case "err":
		return 1, 2
	case "crit", "alert", "emerg":
		return 1, 1
	default:
		return 0, 0
	}
}

// Форматируем уровень события
func winEventLevelName(level int) string {
	switch level {
	case 1:
		return "Critical"
	case 2:
		return "Error"
	case 3:
		return "Warning"
	case 4:
		return "Information"
	case 5:
		return "Verbose"
	default:
		return strconv.Itoa(level)
	}
}

// Возвращает отображаемое имя приоритета для статус бара с учетом ОС (8 уровней для journald и 5 для Windows Events)
func (app *App) priorityLabel() string {
	if app.getOS != "windows" {
		if app.journalPriority == "warning" {
			return "warn"
		}
		return app.journalPriority
	}
	switch app.journalPriority {
	case "debug":
		return "Verbose"
	case "info", "notice":
		return "Information"
	case "warning":
		return "Warning"
	case "err":
		return "Error"
	case "crit", "alert", "emerg":
		return "Critical"
	default:
		return app.journalPriority
	}
}

// Возвращает следующий приоритет для текущей ОС при переключение с помощью хоткея
func (app *App) nextJournalPriority() string {
	if app.getOS == "windows" {
		switch app.journalPriority {
		case "debug":
			return "info"
		case "info", "notice":
			return "warning"
		case "warning":
			return "err"
		case "err":
			return "crit"
		case "crit", "alert", "emerg":
			return "debug"
		default:
			return "debug"
		}
	}
	switch app.journalPriority {
	case "debug":
		return "info"
	case "info":
		return "notice"
	case "notice":
		return "warning"
	case "warning":
		return "err"
	case "err":
		return "crit"
	case "crit":
		return "alert"
	case "alert":
		return "emerg"
	case "emerg":
		return "debug"
	default:
		return app.journalPriority
	}
}

// ---------------------------------------- Filesystem ----------------------------------------

// Базовая структура os.Stat
type fileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

// Дочерние методы os.Stat
func (fi *fileInfo) Name() string       { return fi.name }
func (fi *fileInfo) Size() int64        { return fi.size }
func (fi *fileInfo) ModTime() time.Time { return fi.modTime }
func (fi *fileInfo) Mode() os.FileMode  { return 0o644 } // default rights
func (fi *fileInfo) IsDir() bool        { return false } // only file
func (fi *fileInfo) Sys() any           { return nil }

// Имитация метода os.Stat через exec.Command
func (app *App) statFile(path string) (os.FileInfo, error) {
	if app.sshMode {
		// Ключи для перехода по символическим ссылкам, получения информации о целевых файлах (для проверки доступа) и форматирования вывода
		cmd := app.command(
			"Checking log file",
			context.TODO(),
			"stat", "-L", "-c", "%n|%s|%Y", path,
		)
		output, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		// Парсим вывод stat (пример вывода: /var/log/syslog|8744995|1756116219)
		line := strings.TrimSpace(string(output))
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			return nil, fmt.Errorf("%w: %s", ErrInvalidStat, line)
		}
		// Преобразуем размер и время в int
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, err
		}
		modTimeUnix, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return nil, err
		}
		modTime := time.Unix(modTimeUnix, 0)
		// Создаем кастомный FileInfo
		return &fileInfo{
			name:    parts[0],
			size:    size,
			modTime: modTime,
		}, nil
	} else {
		// В локальном режиме возвращяем стандартный os.Stat
		return os.Stat(path)
	}
}

// Получение массива статистики по всем файлам
func (app *App) statFiles(paths []string) (map[string]os.FileInfo, error) {
	if len(paths) == 0 {
		return make(map[string]os.FileInfo), nil
	}
	// Удаляем лишние символы из путей
	replPaths := strings.Join(paths, "\n")
	replPaths = strings.ReplaceAll(replPaths, "(", "")
	replPaths = strings.ReplaceAll(replPaths, ")", "")
	paths = strings.Split(replPaths, "\n")
	statArgs := append([]string{"-L", "-c", "%n|%s|%Y"}, paths...)
	cmd := app.command(
		"Checking log files",
		context.TODO(),
		"stat", statArgs...,
	)
	output, _ := cmd.Output()
	results := make(map[string]os.FileInfo)
	lines := strings.SplitSeq(strings.TrimSpace(string(output)), "\n")
	for line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			return nil, fmt.Errorf("%w: %s", ErrInvalidStat, line)
		}
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, err
		}
		modTimeUnix, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return nil, err
		}
		modTime := time.Unix(modTimeUnix, 0)
		results[parts[0]] = &fileInfo{
			name:    parts[0],
			size:    size,
			modTime: modTime,
		}
	}
	return results, nil
}

func (app *App) loadFiles(logPath string) {
	// Очищаем массив перед загрузкой новых журналов
	app.logfiles = nil
	var output []byte
	var descriptorCommands map[string]string
	switch logPath {
	case "descriptor":
		// Получаем pid, команду и имя файла (#99)
		cmd := app.command(
			"Loading log file list for process descriptor",
			context.TODO(),
			"lsof", "-F", "pcn",
		)
		// Подавить вывод ошибок при отсутствиее прав доступа (opendir: Permission denied)
		cmd.Stderr = nil
		output, _ = cmd.Output()
		// Разбиваем вывод на строки
		files := strings.Split(strings.TrimSpace(string(output)), "\n")
		// Проверяем, пустой ли вывод lsof (бинарь недоступен или вернул ошибку доступа)
		rawEmpty := len(files) == 0 || (len(files) == 1 && files[0] == "")
		// Очищаем массив перед добавлением отфильтрованных файлов
		output = []byte{}
		descriptorCommands = make(map[string]string)
		var currentCommand string
		// Фильтруем строки с расширением ".log" и собираем имя процесса для каждого файла
		for _, file := range files {
			if file == "" {
				continue
			}
			switch file[0] {
			case 'c':
				currentCommand = file[1:]
			case 'n':
				name := file[1:]
				if strings.HasSuffix(name, ".log") {
					if _, ok := descriptorCommands[name]; !ok {
						descriptorCommands[name] = currentCommand
						output = append(output, []byte(name+"\n")...)
					}
				}
			}
		}
		// Если после фильтрации не осталось ".log" файлов, возвращаем ошибку Permission denied
		if !app.testMode {
			if rawEmpty || len(descriptorCommands) == 0 {
				vError, _ := app.gui.View("varLogs")
				vError.Clear()
				// Меняем цвет окна на красный
				app.fileSystemFrameColor = app.errorColor
				vError.FrameColor = app.fileSystemFrameColor
				// Отключаем курсор и выводим сообщение об ошибке
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31mPermission denied (files not found)\033[0m")
				return
			} else {
				vError, _ := app.gui.View("varLogs")
				app.fileSystemFrameColor = app.frameColor
				if vError.FrameColor != app.frameColor {
					vError.FrameColor = app.selectedFrameColor
				}
				vError.Highlight = true
			}
		} else {
			if rawEmpty || len(descriptorCommands) == 0 {
				log.Print("Error: permission denied (files not found from descriptor)")
			}
		}
	case "varlog":
		logPath = "/var/log/"
		// Загрузка системных журналов для macOS
		if app.getOS == "darwin" {
			args := []string{
				logPath, "/Library/Logs",
				"-type", "f",
				"-name", "*.asl", "-o",
				"-name", "*.log", "-o",
				"-name", "*log*", "-o",
				"-name", "*.[0-9]*", "-o",
				"-name", "*.[0-9].*", "-o",
				"-name", "*.pcap", "-o",
				"-name", "*.pcap.gz", "-o",
				"-name", "*.pcapng", "-o",
				"-name", "*.pcapng.gz",
			}
			cmd := app.command(
				"Loading log file list",
				context.TODO(),
				"find", args...,
			)
			output, _ = cmd.Output()
		} else {
			// Загрузка системных журналов для Linux: все файлы, которые содержат log в расширение или названии (архивы включительно), а также расширение с цифрой (архивные) и pcap/pcapng
			args := []string{
				logPath,
				"-type", "f",
				"-name", "*.log", "-o",
				"-name", "*log*", "-o",
				"-name", "*.[0-9]*", "-o",
				"-name", "*.[0-9].*", "-o",
				"-name", "*.pcap", "-o",
				"-name", "*.pcap", "-o",
				"-name", "*.pcap.gz", "-o",
				"-name", "*.pcapng", "-o",
				"-name", "*.pcapng.gz",
			}
			cmd := app.command(
				"Loading log file list",
				context.TODO(),
				"find", args...,
			)
			output, _ = cmd.Output()
		}
		// Преобразуем вывод команды в строку и делим на массив строк
		files := strings.Split(strings.TrimSpace(string(output)), "\n")
		// Если список файлов пустой, возвращаем ошибку Permission denied
		if !app.testMode {
			if len(files) == 0 || (len(files) == 1 && files[0] == "") {
				vError, _ := app.gui.View("varLogs")
				vError.Clear()
				// Меняем цвет окна на красный
				app.fileSystemFrameColor = app.errorColor
				vError.FrameColor = app.fileSystemFrameColor
				// Отключаем курсор и выводим сообщение об ошибке
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31mPermission denied (files not found)\033[0m")
				return
			} else {
				vError, _ := app.gui.View("varLogs")
				app.fileSystemFrameColor = app.frameColor
				if vError.FrameColor != app.frameColor {
					vError.FrameColor = app.selectedFrameColor
				}
				vError.Highlight = true
			}
		} else {
			if len(files) == 0 || (len(files) == 1 && files[0] == "") {
				log.Print("Error: files not found in /var/log")
			}
		}
		// Добавляем пути по умолчанию для /var/log
		logPaths := []string{
			// Ядро
			"/var/log/dmesg\n",
			// Информация о входах и выходах пользователей, перезагрузках и остановках системы
			"/var/log/wtmp\n",
			// Информация о неудачных попытках входа в систему (например, неправильные пароли)
			"/var/log/btmp\n",
			// Информация о текущих пользователях, их сеансах и входах в систему
			"/var/run/utmp\n",
			"/run/utmp\n",
			// macOS/BSD/RHEL
			"/var/log/secure\n",
			"/var/log/messages\n",
			"/var/log/daemon\n",
			"/var/log/lpd-errs\n",
			"/var/log/security.out\n",
			"/var/log/daily.out\n",
			// Службы
			"/var/log/cron\n",
			"/var/log/ftpd\n",
			"/var/log/ntpd\n",
			"/var/log/named\n",
			"/var/log/dhcpd\n",
		}
		for _, path := range logPaths {
			output = append([]byte(path), output...)
		}
	case "customPath":
		logPath = app.customPath
		cmd := app.command(
			"Loading log file list",
			context.TODO(),
			"find", logPath,
			"-type", "f",
			"-name", "*.log", "-o",
			"-name", "*.log.*", "-o",
			"-name", "*.asl", "-o",
			"-name", "*.pcap", "-o",
			"-name", "*.pcap.gz", "-o",
			"-name", "*.pcapng", "-o",
			"-name", "*.pcapng.gz",
		)
		output, _ = cmd.Output()
		files := strings.Split(strings.TrimSpace(string(output)), "\n")
		if !app.testMode {
			if len(files) == 0 || (len(files) == 1 && files[0] == "") {
				vError, _ := app.gui.View("varLogs")
				vError.Clear()
				// Меняем цвет окна на красный
				app.fileSystemFrameColor = app.errorColor
				vError.FrameColor = app.fileSystemFrameColor
				// Отключаем курсор и выводим сообщение об ошибке
				vError.Highlight = false
				_, _ = fmt.Fprintln(vError, "\033[31mFiles not found\033[0m")
				return
			} else {
				vError, _ := app.gui.View("varLogs")
				app.fileSystemFrameColor = app.frameColor
				if vError.FrameColor != app.frameColor {
					vError.FrameColor = app.selectedFrameColor
				}
				vError.Highlight = true
			}
		} else {
			if len(files) == 0 || (len(files) == 1 && files[0] == "") {
				log.Print("Error: files not found in ", logPath)
			}
		}
	}
	// Формируем массив путей
	logFullPaths := strings.Split(strings.TrimSpace(string(output)), "\n")
	// Получаем статистику по всем файлам одним вызовом в режиме ssh
	var statFiles map[string]os.FileInfo
	if app.sshMode {
		statFiles, _ = app.statFiles(logFullPaths)
	}
	// Карта уникальных путей
	serviceMap := make(map[string]bool)
	// Основной цикл
	for _, logFullPath := range logFullPaths {
		// Удаляем префикс пути и расширение файла в конце
		logName := logFullPath
		if logPath != "descriptor" {
			logName = strings.TrimPrefix(logFullPath, logPath)
		}
		logName = strings.TrimSuffix(logName, ".log")
		logName = strings.TrimSuffix(logName, ".asl")
		logName = strings.TrimSuffix(logName, ".gz")
		logName = strings.TrimSuffix(logName, ".xz")
		logName = strings.TrimSuffix(logName, ".bz2")
		logName = strings.ReplaceAll(logName, "/", " ")
		logName = strings.ReplaceAll(logName, ".log.", ".")
		logName = strings.TrimPrefix(logName, " ")
		// Получаем информацию о файле
		var fileInfo os.FileInfo
		var exists bool
		var err error
		if app.sshMode {
			// Извлекаем статистику из массива
			fileInfo, exists = statFiles[logFullPath]
			// Пропускаем файл, если он не найден в результатах
			if !exists {
				continue
			}
		} else {
			// Запрашиваем статистику для каждого файла в локальном режиме
			fileInfo, err = os.Stat(logFullPath)
			if err != nil {
				// Пропускаем файл, если к нему нет доступа (актуально для статических файлов из переменной logPath)
				continue
			}
		}
		// Проверяем, что файл не пустой
		if fileInfo.Size() == 0 {
			// Пропускаем пустой файл
			continue
		}
		// Получаем дату изменения
		modTime := fileInfo.ModTime()
		// Форматирование даты в формат DD.MM.YYYY HH:MM
		formattedDate := modTime.Format("02.01.2006 15:04")
		// Проверяем, что полного пути до файла еще нет в списке
		if logName != "" && !serviceMap[logFullPath] {
			// Добавляем путь в массив для проверки уникальных путей
			serviceMap[logFullPath] = true
			// Извлекаем имя процесса для файлового дескриптора из собранной карты
			if logPath == "descriptor" {
				processName, ok := descriptorCommands[logFullPath]
				if ok && processName != "" {
					logName = "\x1b[0;33m" + processName + "\033[0m" + ": " + logName
				}
			}
			// Выделение цветом подов и контейнеров k3s из файловой системы
			if strings.HasPrefix(logName, "pods") {
				logName = strings.Replace(logName, "pods", "\033[33mpod\033[0m", 1)
			}
			if strings.HasPrefix(logName, "containers") {
				logName = strings.Replace(logName, "containers", "\033[32mcontainer\033[0m", 1)
			}
			// Добавляем в список
			app.logfiles = append(app.logfiles, Logfile{
				name: "[" + "\033[34m" + formattedDate + "\033[0m" + "] " + logName,
				path: logFullPath,
			})
		}
	}
	// Сортируем по дате
	sort.Slice(app.logfiles, func(i, j int) bool {
		// Извлечение дат из имени
		layout := "02.01.2006 15:04"
		dateI, _ := time.Parse(layout, extractDate(app.logfiles[i].name))
		dateJ, _ := time.Parse(layout, extractDate(app.logfiles[j].name))
		// return dateI.Before(dateJ)
		// Сортировка в обратном порядке
		return dateI.After(dateJ)
	})
	if !app.testMode {
		app.logfilesNotFilter = app.logfiles
		app.applyFilterList()
		v, err := app.gui.View("varLogs")
		if err == nil {
			curTime := time.Now().Format("02.01.2006 15:04:05")
			v.Subtitle = "[ " + curTime + " ]"
		}
	}
}

func (app *App) loadWinFiles(logPath string) {
	app.logfiles = nil
	// Определяем путь по параметру
	switch logPath {
	case "ProgramFiles":
		logPath = app.systemDisk + ":\\"
	case "ProgramData":
		logPath = app.systemDisk + ":\\ProgramData"
	case "WindowsLogs":
		logPath = app.systemDisk + ":\\Windows\\Logs"
	case "WinCustomPath":
		logPath = app.customPath
	}
	// Получаем список корневых директорий
	rootDirs, _ := os.ReadDir(logPath)
	// Для Program Files обходим оба каталога
	if logPath == app.systemDisk+":\\" {
		var dirs []os.DirEntry
		for _, d := range rootDirs {
			if d.Name() == "Program Files" || d.Name() == "Program Files (x86)" {
				dirs = append(dirs, d)
			}
		}
		rootDirs = dirs
	}
	// Ограниченный пул воркеров для параллельного обхода
	maxWorkers := min(runtime.NumCPU(), 16)
	sem := make(chan struct{}, maxWorkers)
	// Доступ к найденным файлам из нескольких горутин
	var mu sync.Mutex
	// Группа ожидания для отслеживания завершения всех горутин
	var wg sync.WaitGroup
	// Список найденных логов и счетчик найденных файлов
	var logfiles []Logfile
	found := 0
	// Получаем статистику и добавляем файл в список
	addFile := func(fullPath, relPath string) {
		fileInfo, err := os.Stat(fullPath)
		mu.Lock()
		found++
		if err == nil && fileInfo.Size() > 0 {
			logName := strings.TrimSuffix(relPath, ".log")
			logName = strings.ReplaceAll(logName, "\\", " ")
			// Переопределяем префикс в название пути для списка Program Files (x86)
			if after, ok := strings.CutPrefix(logName, "Program Files (x86) "); ok {
				logName = "(x86) " + after
			} else if after, ok := strings.CutPrefix(logName, "Program Files "); ok {
				logName = after
			}
			if logName != "" {
				// Форматирование даты в формат DD.MM.YYYY HH:MM
				formattedDate := fileInfo.ModTime().Format("02.01.2006 15:04")
				// Добавляем в список
				logfiles = append(logfiles, Logfile{
					name: "[" + "\033[34m" + formattedDate + "\033[0m" + "] " + logName,
					path: fullPath,
				})
			}
		}
		mu.Unlock()
	}
	// Проверяем файлы внутри customPath
	if logPath == app.customPath {
		for _, rootFile := range rootDirs {
			if !rootFile.IsDir() {
				if strings.HasSuffix(strings.ToLower(rootFile.Name()), ".log") {
					addFile(filepath.Join(logPath, rootFile.Name()), rootFile.Name())
				}
			}
		}
	}
	// Рекурсивно обходим каталог, параллеля обход через семафор
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			fullPath := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				// Не спускаемся в символические ссылки и reparse points
				if entry.Type()&os.ModeSymlink != 0 {
					continue
				}
				select {
				case sem <- struct{}{}:
					wg.Add(1)
					go func(path string) {
						defer wg.Done()
						defer func() { <-sem }()
						walk(path)
					}(fullPath)
				default:
					// Пул занят, обходим синхронно
					walk(fullPath)
				}
			} else if strings.HasSuffix(strings.ToLower(entry.Name()), ".log") {
				relPath, _ := filepath.Rel(logPath, fullPath)
				addFile(fullPath, relPath)
			}
		}
	}
	// Запускаем обход корневых директорий
	for _, rootDir := range rootDirs {
		if rootDir.IsDir() {
			wg.Add(1)
			go func(dir string) {
				defer wg.Done()
				walk(dir)
			}(filepath.Join(logPath, rootDir.Name()))
		}
	}
	// Ждем завершения всех запущенных горутин
	wg.Wait()
	app.logfiles = logfiles
	if !app.testMode {
		// Если список файлов пустой, возвращаем ошибку
		if found == 0 {
			vError, _ := app.gui.View("varLogs")
			vError.Clear()
			app.fileSystemFrameColor = app.errorColor
			vError.FrameColor = app.fileSystemFrameColor
			vError.Highlight = false
			_, _ = fmt.Fprintln(vError, "\033[31mPermission denied (files not found)\033[0m")
			return
		} else {
			vError, _ := app.gui.View("varLogs")
			app.fileSystemFrameColor = app.frameColor
			if vError.FrameColor != app.frameColor {
				vError.FrameColor = app.selectedFrameColor
			}
			vError.Highlight = true
		}
	} else {
		if found == 0 {
			log.Print("Error: files not found in ", logPath)
		}
	}
	// Сортируем по дате
	sort.Slice(app.logfiles, func(i, j int) bool {
		layout := "02.01.2006 15:04"
		dateI, _ := time.Parse(layout, extractDate(app.logfiles[i].name))
		dateJ, _ := time.Parse(layout, extractDate(app.logfiles[j].name))
		return dateI.After(dateJ)
	})
	if !app.testMode {
		app.logfilesNotFilter = app.logfiles
		app.applyFilterList()
		v, err := app.gui.View("varLogs")
		if err == nil {
			curTime := time.Now().Format("02.01.2006 15:04:05")
			v.Subtitle = "[ " + curTime + " ]"
		}
	}
}

// Функция для извлечения первой втречающейся даты в формате DD.MM.YYYY HH:MM
func extractDate(name string) string {
	return dateNameRegex.FindString(name)
}

func (app *App) updateLogsList() {
	v, err := app.gui.View("varLogs")
	if err != nil {
		return
	}
	v.Clear()
	visibleEnd := min(app.startFiles+app.maxVisibleFiles, len(app.logfiles))
	for i := app.startFiles; i < visibleEnd; i++ {
		_, _ = fmt.Fprintln(v, app.logfiles[i].name)
	}
}

func (app *App) nextFileName(v *gocui.View, step int) error {
	_, viewHeight := v.Size()
	app.maxVisibleFiles = viewHeight
	if len(app.logfiles) == 0 {
		return nil
	}
	if app.selectedFile < len(app.logfiles)-1 {
		app.selectedFile += step
		if app.selectedFile >= len(app.logfiles) {
			app.selectedFile = len(app.logfiles) - 1
		}
		if app.selectedFile >= app.startFiles+app.maxVisibleFiles {
			app.startFiles += step
			if app.startFiles > len(app.logfiles)-app.maxVisibleFiles {
				app.startFiles = len(app.logfiles) - app.maxVisibleFiles
			}
			app.updateLogsList()
		}
		if app.selectedFile < app.startFiles+app.maxVisibleFiles {
			return app.selectFileByIndex(app.selectedFile - app.startFiles)
		}
	}
	return nil
}

func (app *App) prevFileName(v *gocui.View, step int) error {
	_, viewHeight := v.Size()
	app.maxVisibleFiles = viewHeight
	if len(app.logfiles) == 0 {
		return nil
	}
	if app.selectedFile > 0 {
		app.selectedFile -= step
		if app.selectedFile < 0 {
			app.selectedFile = 0
		}
		if app.selectedFile < app.startFiles {
			app.startFiles -= step
			if app.startFiles < 0 {
				app.startFiles = 0
			}
			app.updateLogsList()
		}
		if app.selectedFile >= app.startFiles {
			return app.selectFileByIndex(app.selectedFile - app.startFiles)
		}
	}
	return nil
}

func (app *App) selectFileByIndex(index int) error {
	v, err := app.gui.View("varLogs")
	if err != nil {
		return err
	}
	// Обновляем счетчик в заголовке
	re := regexp.MustCompile(`\s\(.+\) >`)
	updateTitle := " (0) >"
	if len(app.logfiles) != 0 {
		updateTitle = " (" + strconv.Itoa(app.selectedFile+1) + "/" + strconv.Itoa(len(app.logfiles)) + ") >"
	}
	v.Title = re.ReplaceAllString(v.Title, updateTitle)
	if err := v.SetCursor(0, index); err != nil {
		return nil
	}
	return nil
}

func (app *App) selectFile(g *gocui.Gui, v *gocui.View) error {
	if v == nil || len(app.logfiles) == 0 {
		return nil
	}
	_, cy := v.Cursor()
	line, err := v.Line(cy)
	if err != nil {
		return err
	}
	app.lastWindow = "varLogs"
	app.lastSelected = strings.TrimSpace(line)
	app.loadLogAsync(func() {
		app.loadFileLogs(strings.TrimSpace(line), true)
	})
	return nil
}

// Функция для чтения файла
func (app *App) loadFileLogs(logName string, newUpdate bool) {
	app.logStateMutex.Lock()
	app.lastContainerizationSystem = ""
	app.logStateMutex.Unlock()
	if logName == "" {
		return
	}
	app.debugStartTime = time.Now()
	// Накапливаем строки локально, чтобы не менять общее состояние во время чтения
	var loadedLines []string
	// Флаг инкрементального чтения хвоста (читаем только новые дописанные байты)
	appendMode := false
	// Фиксируем предыдущий размер файла до его перезаписи (для чтения только новых байт)
	prevSizeFile := app.lastSizeFile
	// В параметре logName имя файла при выборе возвращяется без символов покраски
	// Получаем путь из массива по имени
	var logFullPath string
	for _, logfile := range app.logfiles {
		// Удаляем покраску из имени файла в сохраненном массиве
		logFileName := ansiEscape.ReplaceAllString(logfile.name, "")
		// Ищем переданное в функцию имя файла и извлекаем путь
		if logFileName == logName {
			logFullPath = logfile.path
			break
		}
	}
	// Обновляем статус с названием источника журнала (полный путь к файлу)
	if !app.testMode {
		v, err := app.gui.View("logs")
		if err == nil {
			v.Subtitle = "[ " + logFullPath + " ]"
		}
	}
	if newUpdate {
		app.lastLogPath = logFullPath
		// Фиксируем новую дату изменения и размер для выбранного файла
		fileInfo, err := app.statFile(logFullPath)
		if err != nil {
			return
		}
		fileModTime := fileInfo.ModTime()
		fileSize := fileInfo.Size()
		app.lastDateUpdateFile = fileModTime
		app.lastSizeFile = fileSize
		app.updateFile = true
	} else {
		logFullPath = app.lastLogPath
		// Проверяем дату изменения
		fileInfo, err := app.statFile(logFullPath)
		if err != nil {
			return
		}
		fileModTime := fileInfo.ModTime()
		fileSize := fileInfo.Size()
		// Обновлять файл в горутине, только если есть изменения (проверяем дату модификации и размер)
		if fileModTime != app.lastDateUpdateFile || fileSize != app.lastSizeFile {
			app.lastDateUpdateFile = fileModTime
			app.lastSizeFile = fileSize
			app.updateFile = true
			// Файл только дополнялся (размер вырос без обрезки) - читаем только новые байты
			if fileSize > prevSizeFile {
				appendMode = true
			}
		} else {
			app.updateFile = false
		}
	}
	// Читаем файл, толькое если были изменения
	if app.updateFile {
		// Читаем логи в системе Windows
		if app.getOS == "windows" {
			decodedOutput, stringErrors := app.loadWinFileLog(logFullPath)
			if stringErrors != "nil" && !app.testMode {
				v, _ := app.gui.View("logs")
				v.Clear()
				_, _ = fmt.Fprintln(v, "\033[31mError", stringErrors, "\033[0m")
				return
			}
			if stringErrors != "nil" && app.testMode {
				log.Print("Error: ", stringErrors)
			}
			loadedLines = strings.Split(string(decodedOutput), "\n")
		} else {
			var cmd *appCommand
			// Читаем логи в системах UNIX (Linux/Darwin/*BSD)
			switch {
			// Читаем файлы в формате ASL (Apple System Log)
			case strings.HasSuffix(logFullPath, "asl"):
				cmd = app.command(
					"Reading logs in ASL format",
					context.TODO(),
					"syslog", "-f", logFullPath,
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using syslog tool in ASL (Apple System Log) format.\n", err, "\033[0m")
					return
				}
				if err != nil && app.testMode {
					log.Print("Error: reading log using syslog tool in ASL (Apple System Log) format. ", err)
				}
				loadedLines = strings.Split(string(output), "\n")
			// Читаем журналы Packet Capture в формате pcap/pcapng
			case strings.HasSuffix(logFullPath, "pcap") || strings.HasSuffix(logFullPath, "pcapng"):
				cmd = app.command(
					"Reading logs in pcap format",
					context.TODO(),
					"tcpdump", "-n", "-r", logFullPath,
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using tcpdump tool.\n", err, "\033[0m")
					return
				}
				if err != nil && app.testMode {
					log.Print("Error: reading log using tcpdump tool. ", err)
				}
				loadedLines = strings.Split(string(output), "\n")
			// Packet Filter (PF) Firewall (OpenBSD)
			case strings.HasSuffix(logFullPath, "pflog"):
				cmd = app.command(
					"Reading logs in pflog format",
					context.TODO(),
					"tcpdump", "-e", "-n", "-r", logFullPath,
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using tcpdump tool.\n", err, "\033[0m")
					return
				}
				loadedLines = strings.Split(string(output), "\n")
			// Читаем архивные логи в формате pcap/pcapng (macOS)
			case strings.HasSuffix(logFullPath, "pcap.gz") || strings.HasSuffix(logFullPath, "pcapng.gz"):
				var unpacker = "gzip"
				// Создаем временный файл
				tmpFile, err := os.CreateTemp("", "temp-*.pcap")
				if err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError create temp file.\n", err, "\033[0m")
					return
				}
				// Удаляем временный файл после обработки
				tmpName := tmpFile.Name()
				defer func() { _ = os.Remove(tmpName) }()
				cmdUnzip := app.command(
					"Unpacking pcap archive",
					context.TODO(),
					unpacker, "-dc", logFullPath,
				)
				cmdUnzip.Stdout = tmpFile
				if err := cmdUnzip.Start(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError starting", unpacker, "tool.\n", err, "\033[0m")
					return
				}
				if err := cmdUnzip.Wait(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError decompressing file with", unpacker, "tool.\n", err, "\033[0m")
					return
				}
				// Закрываем временный файл, чтобы tcpdump мог его открыть
				if err := tmpFile.Close(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError closing temp file.\n", err, "\033[0m")
					return
				}
				// Создаем команду для tcpdump
				// Временный файл создается локально, поэтому tcpdump всегда читает его локально
				cmdTcpdump := app.localCommand(
					"Reading logs in pcap format",
					"tcpdump", "-n", "-r", tmpFile.Name(),
				)
				tcpdumpOut, err := cmdTcpdump.StdoutPipe()
				if err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError creating stdout pipe for tcpdump.\n", err, "\033[0m")
					return
				}
				// Запускаем tcpdump
				if err := cmdTcpdump.Start(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError starting tcpdump.\n", err, "\033[0m")
					return
				}
				// Читаем вывод tcpdump построчно
				scanner := bufio.NewScanner(tcpdumpOut)
				var lines []string
				for scanner.Scan() {
					lines = append(lines, scanner.Text())
				}
				if err := scanner.Err(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError reading output from tcpdump.\n", err, "\033[0m")
					return
				}
				// Ожидаем завершения tcpdump
				if err := cmdTcpdump.Wait(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError finishing tcpdump.\n", err, "\033[0m")
					return
				}
				loadedLines = lines
			// Читаем архивные логи (unpack + stdout) в формате: gz/xz/bz2
			case strings.HasSuffix(logFullPath, ".gz") || strings.HasSuffix(logFullPath, ".xz") || strings.HasSuffix(logFullPath, ".bz2"):
				var unpacker string
				var archiveFormat string
				switch {
				case strings.HasSuffix(logFullPath, ".gz"):
					unpacker = "gzip"
					archiveFormat = "gz"
				case strings.HasSuffix(logFullPath, ".xz"):
					unpacker = "xz"
					archiveFormat = "xz"
				case strings.HasSuffix(logFullPath, ".bz2"):
					unpacker = "bzip2"
					archiveFormat = "bz2"
				}
				cmdUnzip := app.command(
					"Unpacking archive log in "+archiveFormat+" format",
					context.TODO(),
					unpacker, "-dc", logFullPath,
				)
				cmdTail := app.command("Reading archive log", context.TODO(), "tail", "-n", app.logViewCount)
				pipe, err := cmdUnzip.StdoutPipe()
				if err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError creating pipe for", unpacker, "tool.\n", err, "\033[0m")
					return
				}
				// Стандартный вывод программы передаем в stdin tail
				cmdTail.Stdin = pipe
				out, err := cmdTail.StdoutPipe()
				if err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError creating stdout pipe for tail.\n", err, "\033[0m")
					return
				}
				// Запуск команд
				if err := cmdUnzip.Start(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError starting", unpacker, "tool.\n", err, "\033[0m")
					return
				}
				if err := cmdTail.Start(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError starting tail from", unpacker, "stdout.\n", err, "\033[0m")
					return
				}
				// Чтение вывода
				output, err := io.ReadAll(out)
				if err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError reading output from tail.\n", err, "\033[0m")
					return
				}
				// Ожидание завершения команд
				if err := cmdUnzip.Wait(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError reading archive log using", unpacker, "tool.\n", err, "\033[0m")
					return
				}
				if err := cmdTail.Wait(); err != nil && !app.testMode {
					vError, _ := app.gui.View("logs")
					vError.Clear()
					_, _ = fmt.Fprintln(vError, " \033[31mError reading log using tail tool.\n", err, "\033[0m")
					return
				}
				// Выводим содержимое
				loadedLines = strings.Split(string(output), "\n")
			// Читаем бинарные файлы с помощью last для wtmp, а также utmp (OpenBSD) и utx.log (FreeBSD)
			case strings.Contains(logFullPath, "wtmp") || strings.Contains(logFullPath, "utmp") || strings.Contains(logFullPath, "utx.log"):
				cmd = app.command(
					"Reading logs in wtmp/utmp/utx format",
					context.TODO(),
					"last", "-f", logFullPath,
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using last tool.\n", err, "\033[0m")
					return
				}
				// Разбиваем вывод на строки
				lines := strings.Split(string(output), "\n")
				var filteredLines []string
				// Фильтруем строки, исключая последнюю строку и пустые строки
				for _, line := range lines {
					trimmedLine := strings.TrimSpace(line)
					if trimmedLine != "" && !strings.Contains(trimmedLine, "begins") {
						filteredLines = append(filteredLines, trimmedLine)
					}
				}
				// Переворачиваем порядок строк
				for i, j := 0, len(filteredLines)-1; i < j; i, j = i+1, j-1 {
					filteredLines[i], filteredLines[j] = filteredLines[j], filteredLines[i]
				}
				loadedLines = filteredLines
			// lastb for btmp
			case strings.Contains(logFullPath, "btmp"):
				cmd = app.command(
					"Reading logs in btmp format",
					context.TODO(),
					"lastb", "-f", logFullPath,
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using lastb tool.\n", err, "\033[0m")
					return
				}
				lines := strings.Split(string(output), "\n")
				var filteredLines []string
				for _, line := range lines {
					trimmedLine := strings.TrimSpace(line)
					if trimmedLine != "" && !strings.Contains(trimmedLine, "begins") {
						filteredLines = append(filteredLines, trimmedLine)
					}
				}
				for i, j := 0, len(filteredLines)-1; i < j; i, j = i+1, j-1 {
					filteredLines[i], filteredLines[j] = filteredLines[j], filteredLines[i]
				}
				loadedLines = filteredLines
			// Выводим содержимое из команды lastlog
			case strings.HasSuffix(logFullPath, "lastlog"):
				cmd = app.command(
					"Reading logs in lastlog format",
					context.TODO(),
					"lastlog",
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using lastlog tool.\n", err, "\033[0m")
					return
				}
				loadedLines = strings.Split(string(output), "\n")
			// lastlogin for FreeBSD
			case strings.HasSuffix(logFullPath, "lastlogin"):
				cmd = app.command(
					"Reading logs in lastlogin format",
					context.TODO(),
					"lastlogin",
				)
				output, err := cmd.Output()
				if err != nil && !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, " \033[31mError reading log using lastlogin tool.\n", err, "\033[0m")
					return
				}
				loadedLines = strings.Split(string(output), "\n")
			default:
				if app.sshMode {
					cmd = app.command(
						"Reading remote log file via tail",
						context.TODO(),
						"tail", "-n", app.logViewCount, logFullPath,
					)
					output, err := cmd.Output()
					if err != nil && !app.testMode {
						v, _ := app.gui.View("logs")
						v.Clear()
						_, _ = fmt.Fprintln(v, " \033[31mError reading log using tail tool.\n", err, "\033[0m")
						return
					}
					loadedLines = strings.Split(string(output), "\n")
				} else {
					if app.logging {
						slog.Info(logFullPath, "action", "Reading log file via io_uring")
					}
					maxLines, _ := strconv.Atoi(app.logViewCount)
					if appendMode {
						// Читаем только новые байты с последнего смещения (stream/append без повторного чтения всего хвоста)
						output, err := readFromOffset(logFullPath, prevSizeFile)
						if err != nil && !app.testMode {
							v, _ := app.gui.View("logs")
							v.Clear()
							_, _ = fmt.Fprintln(v, " \033[31mError reading log file.\n", err, "\033[0m")
							return
						}
						if err != nil && app.testMode {
							log.Print("Error: reading log file. ", err)
						}
						if len(output) == 0 {
							// Нет новых данных - пропускаем обновление
							return
						}
						// Разбиваем новые байты на строки
						newLines := strings.Split(string(output), "\n")
						// Копируем текущий хвост без завершающей пустой строки
						prevLines := app.currentLogLines
						if len(prevLines) > 0 && prevLines[len(prevLines)-1] == "" {
							prevLines = prevLines[:len(prevLines)-1]
						}
						loadedLines = make([]string, 0, len(prevLines)+len(newLines))
						loadedLines = append(loadedLines, prevLines...)
						loadedLines = append(loadedLines, newLines...)
						// Ограничиваем хвост количеством строк logViewCount (отбрасываем самые старые)
						if len(loadedLines) > maxLines+1 {
							loadedLines = loadedLines[len(loadedLines)-(maxLines+1):]
						}
					} else {
						output, err := readLastLines(logFullPath, maxLines)
						if err != nil && !app.testMode {
							v, _ := app.gui.View("logs")
							v.Clear()
							_, _ = fmt.Fprintln(v, " \033[31mError reading log file.\n", err, "\033[0m")
							return
						}
						loadedLines = strings.Split(string(output), "\n")
					}
				}
			}
		}
		app.logStateMutex.Lock()
		app.currentLogLines = loadedLines
		if !app.testMode {
			app.updateDelimiter(newUpdate)
			app.updateDebugLoadTime()
			app.applyFilterLocked(false)
		}
		app.logStateMutex.Unlock()
	}
}

// Функция для чтения файла с опредилением кодировки в Windows
func (app *App) loadWinFileLog(filePath string) (output []byte, stringErrors string) {
	app.logStateMutex.Lock()
	app.lastContainerizationSystem = ""
	app.logStateMutex.Unlock()
	if filePath == "" {
		return nil, "file not selected"
	}
	app.debugStartTime = time.Now()
	// Открываем файл
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Sprintf("open file: %v", err)
	}
	defer func() { _ = file.Close() }()
	// Получаем информацию о файле
	stat, err := file.Stat()
	if err != nil {
		return nil, fmt.Sprintf("get file stat: %v", err)
	}
	// Получаем размер файла
	fileSize := stat.Size()
	// Буфер для хранения последних строк
	var buffer []byte
	lineCount := 0
	// Размер буфера чтения (читаем по 1КБ за раз)
	readSize := int64(1024)
	// Преобразуем строку с максимальным количеством строк в int
	logViewCountInt, _ := strconv.Atoi(app.logViewCount)
	// Читаем файл с конца
	for fileSize > 0 && lineCount < logViewCountInt {
		if fileSize < readSize {
			readSize = fileSize
		}
		_, err := file.Seek(fileSize-readSize, 0)
		if err != nil {
			return nil, fmt.Sprintf("detect the end of a file via seek: %v", err)
		}
		tempBuffer := make([]byte, readSize)
		_, err = file.Read(tempBuffer)
		if err != nil {
			return nil, fmt.Sprintf("read file: %v", err)
		}
		buffer = append(tempBuffer, buffer...)
		lineCount = strings.Count(string(buffer), "\n")
		fileSize -= int64(readSize)
	}
	// Проверка на UTF-16 с BOM
	utf16withBOM := func(data []byte) bool {
		return len(data) >= 2 && ((data[0] == 0xFF && data[1] == 0xFE) || (data[0] == 0xFE && data[1] == 0xFF))
	}
	// Проверка на UTF-16 LE без BOM
	utf16withoutBOM := func(data []byte) bool {
		if len(data)%2 != 0 {
			return false
		}
		for i := 1; i < len(data); i += 2 {
			if data[i] != 0x00 {
				return false
			}
		}
		return true
	}
	var decodedOutput []byte
	switch {
	case utf16withBOM(buffer):
		// Декодируем UTF-16 с BOM
		decodedOutput, err = winUnicode.UTF16(winUnicode.LittleEndian, winUnicode.ExpectBOM).NewDecoder().Bytes(buffer)
		if err != nil {
			return nil, fmt.Sprintf("decoding from UTF-16 with BOM: %v", err)
		}
	case utf16withoutBOM(buffer):
		// Декодируем UTF-16 LE без BOM
		decodedOutput, err = winUnicode.UTF16(winUnicode.LittleEndian, winUnicode.IgnoreBOM).NewDecoder().Bytes(buffer)
		if err != nil {
			return nil, fmt.Sprintf("decoding from UTF-16 LE without BOM: %v", err)
		}
	case utf8.Valid(buffer):
		// Декодируем UTF-8
		decodedOutput = buffer
	default:
		// Декодируем Windows-1251
		decodedOutput, err = charmap.Windows1251.NewDecoder().Bytes(buffer)
		if err != nil {
			return nil, fmt.Sprintf("decoding from Windows-1251: %v", err)
		}
	}
	return decodedOutput, "nil"
}

// ---------------------------------------- Docker/Compose/Podman/Kubernetes ----------------------------------------

func (app *App) loadDockerContainer(containerizationSystem string) {
	if containerizationSystem == "kubernetes" {
		containerizationSystem = "kubectl"
	}
	app.dockerContainers = nil
	// Создаем контекст выполнения удаленных команд по ssh (timeout 5s)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Получаем версию для проверки, что система контейнеризации установлена
	var cmd *appCommand
	switch containerizationSystem {
	case "compose":
		// Корректируем формат команды
		if app.dockerCompose == "docker compose" {
			cmd = app.command(
				"Checking docker compose plugin installation",
				ctx,
				"docker", "compose", "version",
			)
		} else {
			cmd = app.command(
				"Checking docker compose installation",
				ctx, app.dockerCompose, "version",
			)
		}
	case "docker":
		cmd = app.command(
			"Checking "+containerizationSystem+" installation",
			ctx,
			containerizationSystem, "--context", app.dockerContext, "version",
		)
	default:
		cmd = app.command(
			"Checking "+containerizationSystem+" installation",
			ctx,
			containerizationSystem, "version",
		)
	}
	version, err := cmd.Output()
	if err != nil && !app.testMode {
		vError, _ := app.gui.View("docker")
		vError.Clear()
		app.dockerFrameColor = app.errorColor
		vError.FrameColor = app.dockerFrameColor
		vError.Highlight = false
		switch containerizationSystem {
		case "kubectl":
			if strings.Contains(string(version), "Version:") {
				// Проверяем вывод kubectl, может быть ошибка подключения к кластеру
				cmd = app.command(
					"Checking connection to kubernetes cluster",
					ctx,
					containerizationSystem, "get", "nodes",
				)
				output, err := cmd.CombinedOutput()
				if err != nil {
					_, _ = fmt.Fprintln(vError, "\033[31mError connection to the Kubernetes cluster\033[0m")
					app.logStateMutex.Lock()
					app.currentLogLines = []string{string(output)}
					app.updateDebugLoadTime()
					app.applyFilterLocked(false)
					app.logStateMutex.Unlock()
				}
			} else {
				_, _ = fmt.Fprintln(vError, "\033[31m"+containerizationSystem+" not installed (environment not found)\033[0m")
			}
		case "compose":
			_, _ = fmt.Fprintln(vError, "\033[31m"+app.dockerCompose+" not installed (environment not found)\033[0m")
		default:
			_, _ = fmt.Fprintln(vError, "\033[31m"+containerizationSystem+" not installed (environment not found)\033[0m")
		}
		return
	}
	if err != nil && app.testMode {
		switch containerizationSystem {
		case "kubectl":
			log.Print("Error:", containerizationSystem+" not installed or no connection to the Kubernetes cluster")
		case "compose":
			log.Print("Error:", app.dockerCompose+" not installed (environment not found)")
		default:
			log.Print("Error:", containerizationSystem+" not installed (environment not found)")
		}
	}
	switch containerizationSystem {
	case "kubectl":
		// Получаем список подов из k8s
		cmd = app.command(
			"Loading kubernetes pod list",
			ctx,
			containerizationSystem, "get", "pods", "--context", app.kubernetesContext, app.kubernetesNamespace,
			"-o", "jsonpath={range .items[*]}{.metadata.uid} {.metadata.name} {.status.phase} {.metadata.namespace}{\"\\n\"}{end}",
		)
	case "compose":
		logAction := "Loading docker compose stack list"
		// Корректируем положение флага context в команде compose (после docker и перед context)
		if app.dockerCompose == "docker-compose" {
			cmd = app.command(
				logAction,
				ctx,
				app.dockerCompose, "--context", app.dockerContext, "ls", "-a")
		} else {
			cmd = app.command(
				logAction,
				ctx,
				"docker", "--context", app.dockerContext, "compose", "ls", "-a")
		}

	case "podman":
		logAction := "Loading podman container list"
		// #38 Отключаем использование контекста в Podman, если он не задан
		if app.podmanContext == "" {
			cmd = app.command(
				logAction,
				ctx,
				containerizationSystem,
				"ps", "-a",
				"--format", "{{.ID}} {{.Names}} {{.State}}",
			)
		} else {
			cmd = app.command(
				logAction,
				ctx,
				containerizationSystem,
				"--context", app.podmanContext,
				"ps", "-a",
				"--format", "{{.ID}} {{.Names}} {{.State}}",
			)
		}
	// Docker case
	default:
		cmd = app.command(
			"Loading docker container list",
			ctx,
			containerizationSystem,
			"--context", app.dockerContext,
			"ps", "-a",
			"--format", "{{.ID}} {{.Names}} {{.State}}")
	}
	// Ожидаем выполнение в течение 2-х секунд
	cmd.WaitDelay = 2 * time.Second
	output, err := cmd.Output()
	if !app.testMode {
		if err != nil {
			vError, _ := app.gui.View("docker")
			vError.Clear()
			app.dockerFrameColor = app.errorColor
			vError.FrameColor = app.dockerFrameColor
			vError.Highlight = false
			if containerizationSystem == "kubectl" {
				_, _ = fmt.Fprintln(vError, "\033[31mUnable to access the Kubernetes cluster\033[0m")
			} else {
				_, _ = fmt.Fprintln(vError, "\033[31mAccess denied or "+containerizationSystem+" service stopped\033[0m")
			}
			return
		} else {
			vError, _ := app.gui.View("docker")
			vError.Highlight = true
			app.dockerFrameColor = app.frameColor
			if vError.FrameColor != app.frameColor {
				vError.FrameColor = app.selectedFrameColor
			}
		}
	}
	if err != nil && app.testMode {
		if containerizationSystem == "kubectl" {
			log.Print("Error: unable to access the Kubernetes cluster")
		} else {
			log.Print("Error: access denied or " + containerizationSystem + " service stopped")
		}
	}
	var containers []string
	var stringOutput string
	// Парсим вывод compose
	if containerizationSystem == "compose" {
		stacks := strings.Split(strings.TrimSpace(string(output)), "\n")
		// Удаляем первую строку (элемент массива)
		stacks = stacks[1:]
		if len(stacks) != 0 {
			// Удаляем путь к конфигурационному файлу compose для каждой строки (элемента)
			for i, e := range stacks {
				line := strings.Split(e, "/")
				stacks[i] = line[0]
			}
		}
		containers = stacks
		stringOutput = strings.Join(containers, "\n")
	} else {
		containers = strings.Split(strings.TrimSpace(string(output)), "\n")
		stringOutput = string(output)
	}
	// Проверяем, что список контейнеров не пустой
	if !app.testMode {
		if len(containers) == 0 || (len(containers) == 1 && containers[0] == "") {
			vError, _ := app.gui.View("docker")
			vError.Clear()
			vError.Highlight = false
			_, _ = fmt.Fprintln(vError, "\033[32mNo running containers\033[0m")
			return
		} else {
			vError, _ := app.gui.View("docker")
			app.fileSystemFrameColor = app.frameColor
			if vError.FrameColor != app.frameColor {
				vError.FrameColor = app.selectedFrameColor
			}
			vError.Highlight = true
		}
	}
	// Заполняем структуру dockerContainers (название и статус)
	serviceMap := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(stringOutput))
	for scanner.Scan() {
		idName := scanner.Text()
		parts := strings.Fields(idName)
		if idName != "" && !serviceMap[idName] {
			if len(parts) == 0 {
				continue
			}
			serviceMap[idName] = true
			var containerName string
			var containerStatus string
			if containerizationSystem == "compose" {
				// Извлекаем имя стеке из первого параметра (в compose отсутствует id)
				containerName = parts[0]
				// Собираем все статусы в одну строку
				containerStatus = strings.Join(parts[1:], " ")
			} else {
				if len(parts) < 3 {
					continue
				}
				containerName = parts[1]
				containerStatus = parts[2]
			}
			composeStatus := containerStatus
			// Проверяем статус для покраски
			switch {
			case strings.HasPrefix(strings.ToLower(containerStatus), "running") ||
				strings.HasPrefix(strings.ToLower(containerStatus), "succe"):
				containerStatus = "\033[32m"
			case strings.HasPrefix(strings.ToLower(containerStatus), "pending") ||
				strings.HasPrefix(strings.ToLower(containerStatus), "pause") ||
				strings.HasPrefix(strings.ToLower(containerStatus), "restart") ||
				strings.Contains(strings.ToLower(containerStatus), "exited") && strings.Contains(strings.ToLower(containerStatus), "running"):
				containerStatus = "\033[33m"
			default:
				containerStatus = "\033[31m"
			}
			rawContainerName := containerName
			if containerizationSystem == "compose" {
				// Извлекаем количество запущенных контейнеров из статуса
				var runContainersInt int
				runContainersArr := strings.Split(composeStatus, "running(")
				if len(runContainersArr) > 1 {
					runContainersArr = strings.Split(runContainersArr[1], ")")
					runContainersInt, err = strconv.Atoi(runContainersArr[0])
					if err != nil {
						runContainersInt = 0
					}
				} else {
					runContainersArr = []string{"0"}
					runContainersInt = 0
				}
				// Извлекаем количество остановленных и перезапускающихся контейнеров из статуса
				var exitContainersInt int
				var restartContainersInt int
				exitContainersArr := strings.Split(composeStatus, "exited(")
				if len(exitContainersArr) > 1 {
					exitContainersArr = strings.Split(exitContainersArr[1], ")")
					exitContainersInt, err = strconv.Atoi(exitContainersArr[0])
					if err != nil {
						exitContainersInt = 0
					}
				} else {
					exitContainersInt = 0
				}
				restartContainersArr := strings.Split(composeStatus, "restarting(")
				if len(restartContainersArr) > 1 {
					restartContainersArr = strings.Split(restartContainersArr[1], ")")
					restartContainersInt, err = strconv.Atoi(restartContainersArr[0])
					if err != nil {
						restartContainersInt = 0
					}
				} else {
					restartContainersInt = 0
				}
				allContainers := strconv.Itoa(runContainersInt + exitContainersInt + restartContainersInt)
				containerName = "[" + runContainersArr[0] + " of " + allContainers + "] " + containerStatus + containerName + "\033[0m"
			} else {
				containerName = containerStatus + containerName + "\033[0m"
			}
			// Фиксируем название namespace для k8s
			var namespace string
			if containerizationSystem != "kubectl" || len(parts) < 4 || parts[3] == "" {
				namespace = ""
			} else {
				namespace = parts[3]
			}
			app.dockerContainers = append(app.dockerContainers, DockerContainers{
				name:      containerName,
				rawName:   rawContainerName,
				id:        parts[0],
				namespace: namespace,
			})
		}
	}
	sort.Slice(app.dockerContainers, func(i, j int) bool {
		return app.dockerContainers[i].name < app.dockerContainers[j].name
	})
	if !app.testMode {
		app.dockerContainersNotFilter = app.dockerContainers
		app.applyFilterList()
	}
}

func (app *App) updateDockerContainerList() {
	v, err := app.gui.View("docker")
	if err != nil {
		return
	}
	v.Clear()
	visibleEnd := min(app.startDockerContainers+app.maxVisibleDockerContainers, len(app.dockerContainers))
	for i := app.startDockerContainers; i < visibleEnd; i++ {
		_, _ = fmt.Fprintln(v, app.dockerContainers[i].name)
	}
}

func (app *App) nextDockerContainer(v *gocui.View, step int) error {
	_, viewHeight := v.Size()
	app.maxVisibleDockerContainers = viewHeight
	if len(app.dockerContainers) == 0 {
		return nil
	}
	if app.selectedDockerContainer < len(app.dockerContainers)-1 {
		app.selectedDockerContainer += step
		if app.selectedDockerContainer >= len(app.dockerContainers) {
			app.selectedDockerContainer = len(app.dockerContainers) - 1
		}
		if app.selectedDockerContainer >= app.startDockerContainers+app.maxVisibleDockerContainers {
			app.startDockerContainers += step
			if app.startDockerContainers > len(app.dockerContainers)-app.maxVisibleDockerContainers {
				app.startDockerContainers = len(app.dockerContainers) - app.maxVisibleDockerContainers
			}
			app.updateDockerContainerList()
		}
		if app.selectedDockerContainer < app.startDockerContainers+app.maxVisibleDockerContainers {
			return app.selectDockerByIndex(app.selectedDockerContainer - app.startDockerContainers)
		}
	}
	return nil
}

func (app *App) prevDockerContainer(v *gocui.View, step int) error {
	_, viewHeight := v.Size()
	app.maxVisibleDockerContainers = viewHeight
	if len(app.dockerContainers) == 0 {
		return nil
	}
	if app.selectedDockerContainer > 0 {
		app.selectedDockerContainer -= step
		if app.selectedDockerContainer < 0 {
			app.selectedDockerContainer = 0
		}
		if app.selectedDockerContainer < app.startDockerContainers {
			app.startDockerContainers -= step
			if app.startDockerContainers < 0 {
				app.startDockerContainers = 0
			}
			app.updateDockerContainerList()
		}
		if app.selectedDockerContainer >= app.startDockerContainers {
			return app.selectDockerByIndex(app.selectedDockerContainer - app.startDockerContainers)
		}
	}
	return nil
}

func (app *App) selectDockerByIndex(index int) error {
	v, err := app.gui.View("docker")
	if err != nil {
		return err
	}
	// Обновляем счетчик в заголовке
	re := regexp.MustCompile(`\s\(.+\) >`)
	updateTitle := " (0) >"
	if len(app.dockerContainers) != 0 {
		updateTitle = " (" + strconv.Itoa(app.selectedDockerContainer+1) + "/" + strconv.Itoa(len(app.dockerContainers)) + ") >"
	}
	v.Title = re.ReplaceAllString(v.Title, updateTitle)
	if err := v.SetCursor(0, index); err != nil {
		return nil
	}
	return nil
}

func (app *App) selectDocker(g *gocui.Gui, v *gocui.View) error {
	if v == nil || len(app.dockerContainers) == 0 {
		return nil
	}
	_, cy := v.Cursor()
	line, err := v.Line(cy)
	if err != nil {
		return err
	}
	app.lastWindow = "docker"
	app.lastSelected = strings.TrimSpace(line)
	app.loadLogAsync(func() {
		app.loadDockerLogs(strings.TrimSpace(line), true)
	})
	return nil
}

func (app *App) loadDockerLogs(containerName string, newUpdate bool) {
	// Прерываем выполнение функции, если имя контейнера пустое (при выборе пустого поля с помощью мыши)
	if containerName == "" {
		return
	}
	app.debugStartTime = time.Now()
	containerizationSystem := app.selectContainerizationSystem
	// Накапливаем строки локально, чтобы не менять общее состояние во время чтения
	var loadedLines []string
	// Флаг инкрементального чтения хвоста json-файла контейнера (только новые байты)
	appendMode := false
	// Фиксируем предыдущий размер файла до его перезаписи (для чтения только новых байт)
	prevSizeFile := app.lastSizeFile
	// Контейнеры compose для уникальной покраски префиксов
	var composeContainers []string
	var updateComposeColors bool
	// Сохраняем систему контейнеризации для автообновления при смене окна
	app.logStateMutex.Lock()
	if newUpdate {
		app.lastContainerizationSystem = app.selectContainerizationSystem
	} else {
		containerizationSystem = app.lastContainerizationSystem
	}
	app.logStateMutex.Unlock()
	// Обновляем статус с названием источника журнала (имя контейнера)
	if !app.testMode {
		v, err := app.gui.View("logs")
		if err == nil {
			v.Subtitle = "[ " + containerizationSystem + "/" + containerName + " ]"
		}
	}
	if !app.testMode {
		v, err := app.gui.View("logs")
		containerNameWithoutStatus := containerName
		containerNameSplit := strings.Split(containerNameWithoutStatus, "] ")
		if len(containerNameSplit) == 2 && len(containerNameSplit[1]) > 0 {
			containerNameWithoutStatus = containerNameSplit[1]
		}
		if err == nil {
			v.Subtitle = "[ " + containerizationSystem + "/" + containerNameWithoutStatus + " ]"
		}
	}
	if containerizationSystem == "kubernetes" {
		containerizationSystem = "kubectl"
	}
	// Извлекаем id контейнера и namespace для подов k8s
	var containerId string
	var namespace string
	for _, dockerContainer := range app.dockerContainers {
		dockerContainerName := ansiEscape.ReplaceAllString(dockerContainer.name, "")
		if dockerContainerName == containerName {
			containerId = dockerContainer.id
			namespace = dockerContainer.namespace
		}
	}
	// Сохраняем id контейнера для автообновления при смене окна
	if newUpdate {
		app.lastContainerId = containerId
	} else {
		containerId = app.lastContainerId
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Читаем журналы Docker из файловой системы в формате JSON (если не отключено флагом и docker context default)
	var readFileContainer bool
	if containerizationSystem == "docker" && !app.dockerStreamLogs && app.dockerContext == "default" {
		// Получаем путь к журналу контейнера в файловой системе по id с помощью метода docker cli
		cmd := app.command("Reading "+containerName+" container logs from file system", ctx, "docker", "inspect", "--format", "{{.LogPath}}", containerId)
		logFilePathBytes, err := cmd.Output()
		if err != nil && !app.testMode {
			v, _ := app.gui.View("logs")
			v.Clear()
			_, _ = fmt.Fprintln(v, "\033[31mError get log path via docker inspect:", err, "\033[0m")
			return
		}
		if err != nil && app.testMode {
			log.Print("Error: get log path via docker inspect. ", err)
		}
		logFilePath := strings.TrimSpace(string(logFilePathBytes))
		// Для локального чтения заранее определяем изменения файла, чтобы дочитывать только новые байты и пропускать чтение без изменений
		if !app.sshMode {
			app.updateFile = false
			fileInfo, statErr := app.statFile(logFilePath)
			if statErr != nil {
				// Ошибка доступа к файлу - попытаемся прочитать как обычно, ошибка чтения запустит fallback к потоку
				app.updateFile = true
			} else if newUpdate || fileInfo.ModTime() != app.lastDateUpdateFile || fileInfo.Size() != app.lastSizeFile {
				app.lastDateUpdateFile = fileInfo.ModTime()
				app.lastSizeFile = fileInfo.Size()
				app.updateFile = true
				// Файл только дополнялся (размер вырос без обрезки) - читаем только новые байты
				if !newUpdate && fileInfo.Size() > prevSizeFile {
					appendMode = true
				}
			}
		}
		// Читаем файл с конца. Для локального файла используем io_uring или использует tail на стороне SSH
		var output []byte
		switch {
		case app.sshMode:
			cmd = app.command(
				"Reading "+containerName+" container logs from file system",
				ctx,
				"tail", "-n", app.logViewCount, logFilePath,
			)
			output, err = cmd.Output()
		case appendMode:
			if app.logging {
				slog.Info(logFilePath, "action", "Reading "+containerName+" container logs with io_uring (append)")
			}
			output, err = readFromOffset(logFilePath, prevSizeFile)
		case app.updateFile:
			if app.logging {
				slog.Info(logFilePath, "action", "Reading "+containerName+" container logs with io_uring")
			}
			maxLines, _ := strconv.Atoi(app.logViewCount)
			output, err = readLastLines(logFilePath, maxLines)
		}
		// Если ошибка чтения, значит нет доступа и переходим к чтению из потока
		if err != nil && app.dockerStreamLogsStatus == "json" {
			readFileContainer = false
			app.dockerStreamLogsStatus = app.dockerStreamMode
			app.dockerStreamLogs = true
			if !app.testMode {
				go func() {
					text := "Access denied to json logs (use root)"
					app.showInterfaceInfo(g, true, text)
					time.Sleep(3 * time.Second)
					app.closeInfo(g)
				}()
			}
		} else {
			readFileContainer = true
			app.dockerStreamLogsStatus = "json"
		}
		if readFileContainer {
			// Определяем изменения файла после чтения
			if app.sshMode {
				fileInfo, statErr := app.statFile(logFilePath)
				if statErr != nil {
					return
				}
				fileModTime := fileInfo.ModTime()
				fileSize := fileInfo.Size()
				if newUpdate || fileModTime != app.lastDateUpdateFile || fileSize != app.lastSizeFile {
					app.lastDateUpdateFile = fileModTime
					app.lastSizeFile = fileSize
					app.updateFile = true
				} else {
					app.updateFile = false
				}
			}
			// Читаем файл, толькое если были изменения
			if app.updateFile {
				// Разбиваем строки на массив
				lines := strings.Split(strings.TrimSpace(string(output)), "\n")
				var formattedLines []string
				// Обрабатываем вывод в формате JSON построчно
				for _, line := range lines {
					// JSON-структура для парсинга
					var jsonData map[string]any
					err := json.Unmarshal([]byte(line), &jsonData)
					if err != nil {
						continue
					}
					// Извлекаем JSON данные
					stream, _ := jsonData["stream"].(string)
					timeStr, _ := jsonData["time"].(string)
					logMessage, _ := jsonData["log"].(string)
					// Проверяем режим вывода потоков и пропускаем лишние строки
					// Если текущий режим соответствует стандартному выводу и текущая строка содержит поток ошибки (или наоборот), пропускаем интерацию
					if app.dockerStreamMode == "stdout" && stream == "stderr" {
						continue
					}
					if app.dockerStreamMode == "stderr" && stream == "stdout" {
						continue
					}
					// Удаляем встроенный экранированный символ переноса строки
					logMessage = strings.TrimSuffix(logMessage, "\n")
					// Парсим строку времени в объект time.Time
					parsedTime, err := time.Parse(time.RFC3339Nano, timeStr)
					if err == nil {
						// Форматируем дату в формате: YYYY-MM-DDTHH:MM:SS.MS(x9)Z
						timeStr = parsedTime.Format("2006-01-02T15:04:05.000000000Z")
					}
					var formattedLine string
					// Заполняем строку в формате
					switch {
					case app.timestampDocker && app.streamTypeDocker:
						// stream time log
						formattedLine = fmt.Sprintf("%s %s %s", stream, timeStr, logMessage)
					case app.timestampDocker && !app.streamTypeDocker:
						// time log
						formattedLine = fmt.Sprintf("%s %s", timeStr, logMessage)
					case !app.timestampDocker && app.streamTypeDocker:
						// stream log
						formattedLine = fmt.Sprintf("%s %s", stream, logMessage)
					case !app.timestampDocker && !app.streamTypeDocker:
						// log only
						formattedLine = logMessage
					}
					formattedLines = append(formattedLines, formattedLine)
					// Если это последняя строка в выводе, добавляем перенос строки
				}
				if appendMode {
					// Дописываем только новые отформатированные строки к текущему хвосту
					loadedLines = make([]string, 0, len(app.currentLogLines)+len(formattedLines))
					loadedLines = append(loadedLines, app.currentLogLines...)
					loadedLines = append(loadedLines, formattedLines...)
					// Ограничиваем хвост количеством строк logViewCount (отбрасываем самые старые)
					maxLines, _ := strconv.Atoi(app.logViewCount)
					if len(loadedLines) > maxLines {
						loadedLines = loadedLines[len(loadedLines)-maxLines:]
					}
				} else {
					loadedLines = formattedLines
				}
			}
		}
	}
	// Читаем лог через docker cli (если файл не найден или к нему нет доступа) или для compose/podman/kubectl
	if !readFileContainer || containerizationSystem != "docker" {
		// Извлекаем имя без статуса в containerId для docker compose и Kubernetes
		if containerizationSystem == "compose" || containerizationSystem == "kubectl" {
			parts := strings.Split(containerName, "] ")
			if len(parts) > 1 {
				containerId = parts[1]
			} else {
				containerId = parts[0]
			}
		}
		var cmd *appCommand
		logAction := "Reading " + containerName + " container logs"
		switch containerizationSystem {
		case "kubectl":
			// Собираем timezone с учетом смещения UTC
			sinceTimestamp := app.sinceFilterText + "T00:00:00" + app.timezoneFilter
			// Формируем флаги для команды kubectl с предварительно извлеченным namespace при выборе пода
			args := []string{
				containerizationSystem, "logs",
				"--context", app.kubernetesContext,
				"-n", namespace,
				"--tail", app.logViewCount,
				"--all-containers=true",
				"--prefix=true",
				"--ignore-errors=true",
				"--insecure-skip-tls-verify-backend=true",
				"--timestamps=true",
			}
			// Добавляем фильтрацию по дате
			if app.sinceDateFilterMode {
				args = append([]string{
					containerizationSystem,
					"logs",
					"--since-time",
					sinceTimestamp,
				}, args[2:]...)
			}
			// Добавляем флаг для отображения логов предыдущего инстанса контейнеров пода (#98)
			if app.kubernetesPreviousPods == "previous" {
				args = append(args, "--previous")
			}
			args = append(args, containerId)
			cmd = app.command(
				logAction,
				ctx,
				args[0], args[1:]...,
			)
		case "compose":
			// Сначала получаем список контейнеров в стеке Compose
			if newUpdate {
				composeContainers = app.getContainersFromCompose(containerId)
				updateComposeColors = true
			}
			sinceTimestamp := app.sinceFilterText + "T00:00:00" + app.timezoneFilter
			untilTimestamp := app.untilFilterText + "T00:00:00" + app.timezoneFilter
			if app.dockerCompose == "docker compose" {
				switch {
				case app.sinceDateFilterMode && app.untilDateFilterMode:
					cmd = app.command(
						logAction,
						ctx,
						"docker", "--context", app.dockerContext, "compose", "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--since", sinceTimestamp,
						"--until", untilTimestamp,
						"--tail", app.logViewCount)
				case app.sinceDateFilterMode && !app.untilDateFilterMode:
					cmd = app.command(
						logAction,
						ctx,
						"docker", "--context", app.dockerContext, "compose", "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--since", sinceTimestamp,
						"--tail", app.logViewCount)
				case !app.sinceDateFilterMode && app.untilDateFilterMode:
					cmd = app.command(
						logAction,
						ctx,
						"docker", "--context", app.dockerContext, "compose", "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--until", untilTimestamp,
						"--tail", app.logViewCount)
				default:
					cmd = app.command(
						logAction,
						ctx,
						"docker", "--context", app.dockerContext, "compose", "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--tail", app.logViewCount)
				}
			} else {
				switch {
				case app.sinceDateFilterMode && app.untilDateFilterMode:
					cmd = app.command(
						logAction,
						ctx,
						app.dockerCompose, "--context", app.dockerContext, "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--since", sinceTimestamp,
						"--until", untilTimestamp,
						"--tail", app.logViewCount)
				case app.sinceDateFilterMode && !app.untilDateFilterMode:
					cmd = app.command(
						logAction,
						ctx,
						app.dockerCompose, "--context", app.dockerContext, "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--since", sinceTimestamp,
						"--tail", app.logViewCount)
				case !app.sinceDateFilterMode && app.untilDateFilterMode:
					cmd = app.command(
						logAction,
						ctx,
						app.dockerCompose, "--context", app.dockerContext, "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--until", untilTimestamp,
						"--tail", app.logViewCount)
				default:
					cmd = app.command(
						logAction,
						ctx,
						app.dockerCompose, "--context", app.dockerContext, "--project-name", containerId, "logs", "--timestamps", "--no-color",
						"--tail", app.logViewCount)
				}
			}
		// Podman and Docker case
		default:
			// Формируем опции для выполнения команды
			cmdOptions := []string{}
			// #38 Добавляем название контекста с проверкой флага для Podman
			if containerizationSystem == "docker" {
				cmdOptions = append(cmdOptions, "--context", app.dockerContext)
			} else if containerizationSystem == "podman" && app.podmanContext != "" {
				cmdOptions = append(cmdOptions, "--context", app.podmanContext)
			}
			// Добавляем фильтрацию по времени
			sinceTimestamp := app.sinceFilterText + "T00:00:00" + app.timezoneFilter
			untilTimestamp := app.untilFilterText + "T00:00:00" + app.timezoneFilter
			switch {
			case app.sinceDateFilterMode && app.untilDateFilterMode:
				cmdOptions = append(
					cmdOptions, "logs", "--timestamps", "--tail", app.logViewCount,
					"--since", sinceTimestamp,
					"--until", untilTimestamp,
				)
			case app.sinceDateFilterMode && !app.untilDateFilterMode:
				cmdOptions = append(
					cmdOptions, "logs", "--timestamps", "--tail", app.logViewCount,
					"--since", sinceTimestamp,
				)
			case !app.sinceDateFilterMode && app.untilDateFilterMode:
				cmdOptions = append(
					cmdOptions, "logs", "--timestamps", "--tail", app.logViewCount,
					"--until", untilTimestamp,
				)
			default:
				cmdOptions = append(
					cmdOptions, "logs", "--timestamps", "--tail", app.logViewCount,
				)
			}
			// Формируем команду: containerizationSystem cmdOptions containerId
			cmd = app.command(
				logAction,
				ctx,
				containerizationSystem, append(cmdOptions, containerId)...,
			)
		}
		// Ожидаем выполнение в течение 2-х секунд
		cmd.WaitDelay = 2 * time.Second
		// Храним байты вывода
		var stdoutBytes, stderrBytes []byte
		var stdoutErr, stderrErr error
		// Храним комбинированный вывод двух потоков
		var combined []dockerLogLines
		switch {
		// Читаем только один поток в режиме stdout для Docker или compose и kubectl
		case app.dockerStreamMode == "stdout" || containerizationSystem == "compose" || containerizationSystem == "kubectl":
			// Читаем стандартный вывод
			stdoutPipe, _ := cmd.StdoutPipe()
			_ = cmd.Start()
			stdoutBytes, stdoutErr = io.ReadAll(stdoutPipe)
			// Дожидаемся завершения процесса, чтобы освободить ресурсы
			_ = cmd.Wait()
			stdoutLines := strings.Split(string(stdoutBytes), "\n")
			// Удаляем последнюю пустую строку
			if len(stdoutLines) > 0 && stdoutLines[len(stdoutLines)-1] == "" {
				stdoutLines = stdoutLines[0 : len(stdoutLines)-1]
			}
			// Проверяем stdout на ошибки, если в выводе одна строка (например, 502 Bad Gateway в kubectl)
			if len(stdoutLines) <= 1 {
				lastLineContext := ""
				// Проверяем на пустую строку
				if len(stdoutLines) > 0 && len(stdoutLines[0]) > 0 {
					lastLineContext = stdoutLines[0]
				}
				combined = append(combined, dockerLogLines{
					isError:   false,
					timestamp: time.Now(),
					content:   lastLineContext,
				})
			} else {
				// Формируем итоговый массив
				for _, line := range stdoutLines {
					// Пропускаем пустые строки
					if strings.TrimSpace(line) == "" {
						continue
					}
					var ts time.Time
					var err error
					// Извлекаем timestamp
					switch containerizationSystem {
					case "compose":
						// Сначала извлекаем имя сервиса
						parts1 := strings.SplitN(line, " | ", 2)
						if len(parts1) < 2 {
							continue
						}
						// Затем извлекаем timestamp
						parts2 := strings.SplitN(parts1[1], " ", 2)
						tsStr := strings.TrimSpace(parts2[0])
						ts, err = time.Parse(time.RFC3339Nano, tsStr)
					case "kubectl":
						// Сначала извлекаем префикс (название пода и контейнера в формате [pod/<podName>/<containerName>])
						parts1 := strings.SplitN(line, "] ", 2)
						if len(parts1) < 2 {
							continue
						}
						// Затем извлекаем timestamp
						parts2 := strings.SplitN(parts1[1], " ", 2)
						tsStr := strings.TrimSpace(parts2[0])
						ts, err = time.Parse(time.RFC3339Nano, tsStr)
					default:
						// Извлекаем время из префикса docker/podman
						ts, err = parseTimestamp(line)
					}
					if err != nil {
						continue
					}
					combined = append(combined, dockerLogLines{
						isError:   false,
						timestamp: ts,
						content:   line,
					})
				}
				// Сортируем вывод по timestamp для compose
				if containerizationSystem == "compose" {
					sort.Slice(
						combined,
						func(i, j int) bool {
							return combined[i].timestamp.Before(combined[j].timestamp)
						},
					)
				}
			}
		case app.dockerStreamMode == "stderr":
			// Читаем вывод ошибок
			stderrPipe, _ := cmd.StderrPipe()
			_ = cmd.Start()
			stderrBytes, stderrErr = io.ReadAll(stderrPipe)
			// Дожидаемся завершения процесса, чтобы освободить ресурсы
			_ = cmd.Wait()
			stderrLines := strings.Split(string(stderrBytes), "\n")
			// Формируем итоговый массив
			for _, line := range stderrLines {
				if strings.TrimSpace(line) == "" {
					continue
				}
				ts, err := parseTimestamp(line)
				if err != nil {
					continue
				}
				combined = append(combined, dockerLogLines{
					isError:   true,
					timestamp: ts,
					content:   line,
				})
			}
		default:
			// Читаем стандартный вывод
			stdoutPipe, _ := cmd.StdoutPipe()
			// Читаем вывод ошибок
			stderrPipe, _ := cmd.StderrPipe()
			// Запускаем команду
			_ = cmd.Start()
			// Читаем два потока параллельно, чтобы не блокировать
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				stdoutBytes, stdoutErr = io.ReadAll(stdoutPipe)
			}()
			go func() {
				defer wg.Done()
				stderrBytes, stderrErr = io.ReadAll(stderrPipe)
			}()
			wg.Wait()
			_ = cmd.Wait()
			// Обработка ошибок чтения
			if stdoutErr != nil || stderrErr != nil {
				if !app.testMode {
					v, _ := app.gui.View("logs")
					v.Clear()
					_, _ = fmt.Fprintln(v, "\033[31mError getting logs from", containerName, "(id:", containerId, ")", "container.\033[0m")
					return
				} else {
					log.Print("Error: getting logs from ", containerName, " (id:", containerId, ")", " container.")
				}
			}
			// Получаем 2 массива вывода
			stdoutLines := strings.Split(string(stdoutBytes), "\n")
			stderrLines := strings.Split(string(stderrBytes), "\n")
			// Объединяем два массив
			for _, line := range stdoutLines {
				if strings.TrimSpace(line) == "" {
					continue
				}
				ts, err := parseTimestamp(line)
				if err != nil {
					continue
				}
				combined = append(combined, dockerLogLines{
					isError:   false,
					timestamp: ts,
					content:   line,
				})
			}
			for _, line := range stderrLines {
				if strings.TrimSpace(line) == "" {
					continue
				}
				ts, err := parseTimestamp(line)
				if err != nil {
					continue
				}
				combined = append(combined, dockerLogLines{
					isError:   true,
					timestamp: ts,
					content:   line,
				})
			}
			// Cортируем итоговый массив по timestamp
			sort.Slice(
				combined,
				func(i, j int) bool {
					return combined[i].timestamp.Before(combined[j].timestamp)
				},
			)
		}
		// Обновляем префиксы
		var finalLines []string
		for _, entry := range combined {
			entryLine := entry.content
			switch containerizationSystem {
			case "compose":
				prefixIndex := strings.Index(entryLine, "|")
				if prefixIndex != -1 {
					// Удаляем табуляцию из названия контейнера в префиксе compose
					beforePrefixLine := entryLine[:prefixIndex]
					beforePrefixLine = strings.TrimSpace(beforePrefixLine)
					// Удаляем индекс разделителя "|"
					afterPrefixLine := entryLine[prefixIndex+1:]
					// Заключаем название контейнера в квадратные скобки
					entryLine = "[" + beforePrefixLine + "]" + afterPrefixLine
				}
			case "kubectl":
				// Удаляем префикс названия типа объекта "pod/"
				entryLine = strings.Replace(entryLine, "pod/", "", 1)
			}
			// Удаляем из строки timestamp
			if !app.timestampDocker {
				entryLine = removeTimestamp(entryLine, containerizationSystem)
			}
			// Не добавляем префексы названия потока в отключенном режиме для Docker (а также для compose и kubectl по умолчанию)
			if !app.streamTypeDocker || containerizationSystem == "compose" || containerizationSystem == "kubectl" {
				finalLines = append(finalLines, entryLine)
			} else {
				prefix := "stdout "
				if entry.isError {
					prefix = "stderr "
				}
				finalLine := prefix + entryLine
				finalLines = append(finalLines, finalLine)
			}
		}
		loadedLines = finalLines
	}
	app.logStateMutex.Lock()
	if updateComposeColors {
		// Предварительно очищаем карту
		clear(app.uniquePrefixColorMap)
		// Заполняем карту уникальных цветов для уникальной покраски названия контейнеров в префиксах compose
		for _, containerName := range composeContainers {
			if containerName != "" {
				newColor := uniquePrefixColorArr[len(app.uniquePrefixColorMap)%len(uniquePrefixColorArr)]
				app.uniquePrefixColorMap[containerName] = newColor
			}
		}
	}
	// Обновляем фильтр и делиметр всегда для потоков ИЛИ если есть изменения в файле при его чтение
	if !readFileContainer || (readFileContainer && app.updateFile) || containerizationSystem != "docker" {
		app.currentLogLines = loadedLines
		app.updateDelimiter(newUpdate)
		app.updateDebugLoadTime()
		app.applyFilterLocked(false)
	}
	app.logStateMutex.Unlock()
}

// Функция для получения массива из названия контейнеров в заданном проекте Compose
func (app *App) getContainersFromCompose(projectName string) []string {
	var cmd *appCommand
	logAction := "Loading docker compose stack list"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if app.dockerCompose == "docker-compose" {
		cmd = app.command(
			logAction,
			ctx,
			app.dockerCompose,
			"--context", app.dockerContext, "--project-name", projectName, "ps", "-a", "--services",
		)
	} else {
		cmd = app.command(
			logAction,
			ctx,
			"docker",
			"--context", app.dockerContext, "compose", "--project-name", projectName, "ps", "-a", "--services",
		)
	}
	cmd.WaitDelay = 2 * time.Second
	output, err := cmd.Output()
	if err == nil {
		containerNameArr := strings.Split(strings.TrimSpace(string(output)), "\n")
		return containerNameArr
	} else {
		return []string{}
	}
}

// Функция извлечения timestamp для сортировки
func parseTimestamp(line string) (time.Time, error) {
	// Делим строку на две части по первому пробелу
	parts := strings.SplitN(line, " ", 2)
	// Удаляем лишние пробелы
	tsStr := strings.TrimSpace(parts[0])
	// Парсим строку (извлекаем временную метку)
	return time.Parse(time.RFC3339Nano, tsStr)
}

// Функция для удаления timestamp из строки
func removeTimestamp(line string, containerizationSystem string) string {
	// Удаляем слово до первого пробела для Docker или Podman
	if containerizationSystem == "docker" || containerizationSystem == "podman" {
		// Находим индекс первого пробела
		_, after, ok := strings.Cut(line, " ")
		// Если пробела нет, возвращаем строку как есть
		if !ok {
			return line
		}
		// Возвращаем строку начиная с символа после первого пробела
		return after
	} else {
		// Удаляем второй индекс для compose или kubectl
		lineArr := strings.Split(line, " ")
		if len(lineArr) < 3 {
			return line
		} else {
			// Собираем массив в строку без второго индекса
			linePrefix := lineArr[0]
			lineText := strings.Join(lineArr[2:], " ")
			return linePrefix + " " + lineText
		}
	}
}

// ---------------------------------------- Filter ----------------------------------------

// Редактор обработки ввода текста для фильтрации
func (app *App) createFilterEditor(window string) gocui.Editor {
	return gocui.EditorFunc(func(v *gocui.View, key gocui.Key, ch rune, mod gocui.Modifier) {
		switch {
		// Добавляем символ в поле ввода
		case ch != 0 && mod == 0:
			v.EditWrite(ch)
		// Добавляем пробел
		case key == gocui.KeySpace:
			v.EditWrite(' ')
		// Удаляем символ слева от курсора
		case key == gocui.KeyBackspace || key == gocui.KeyBackspace2:
			v.EditDelete(true)
		// Удаляем символ справа от курсора
		case key == gocui.KeyDelete:
			v.EditDelete(false)
		// Быстрое перещенеие курсора влево
		case key == gocui.KeyArrowLeft && (mod == gocui.ModAlt || mod == gocui.ModMouseCtrl):
			buffer := v.Buffer()
			cursor, _ := v.Cursor()
			if len(buffer) > 0 && cursor > 0 {
				position := strings.LastIndex(buffer[0:cursor], " ")
				if position == -1 {
					_ = v.SetCursor(0, 0)
				} else {
					_ = v.SetCursor(position, 0)
				}
			}
			return
		// Быстрое перещенеие курсора вправо
		case key == gocui.KeyArrowRight && (mod == gocui.ModAlt || mod == gocui.ModMouseCtrl):
			buffer := v.Buffer()
			cursor, _ := v.Cursor()
			if len(buffer) > 0 && cursor < len(buffer) {
				position := strings.Index(buffer[cursor:len(buffer)-1], " ")
				if position == -1 {
					_ = v.SetCursor(len(buffer), 0)
				} else {
					_ = v.SetCursor(cursor+position+1, 0)
				}
			}
			return
		// Перемещение курсора влево
		case key == gocui.KeyArrowLeft:
			v.MoveCursor(-1, 0)
			return
		// Перемещение курсора вправо
		case key == gocui.KeyArrowRight:
			v.MoveCursor(1, 0)
			return
		}
		switch window {
		case "logs":
			// Обновляем текст в буфере
			app.filterText = strings.TrimSpace(v.Buffer())
			// Применяем функцию фильтрации к выводу записей журнала с задержкой (дебаунс)
			app.scheduleFilterDebounce()
		case "lists":
			app.filterListText = strings.TrimSpace(v.Buffer())
			app.applyFilterList()
		}
	})
}

// Планирование применения фильтра с задержкой, чтобы не пересчитывать вывод на каждое нажатие до срабатывания таймера (#91)
func (app *App) scheduleFilterDebounce() {
	// Отменяем предыдущий отложенный запуск, если он еще не сработал
	if app.filterDebounceTimer != nil {
		app.filterDebounceTimer.Stop()
	}
	// Планируем новое применение фильтра через заданную задержку
	app.filterDebounceTimer = time.AfterFunc(app.filterDebounce, func() {
		// Выполняем применение фильтра в основном цикле gocui
		app.gui.Update(func(g *gocui.Gui) error {
			app.applyFilter(true)
			return nil
		})
	})
}

// Функция для фильтрации по дате
func (app *App) timestampFilterEditor(window string) gocui.Editor {
	return gocui.EditorFunc(func(v *gocui.View, key gocui.Key, ch rune, mod gocui.Modifier) {
		customLeft, _ := getHotkey(config.Hotkeys.Left, "h")
		customRight, _ := getHotkey(config.Hotkeys.Right, "l")
		disableFilterByDate, _ := getHotkey(config.Hotkeys.DisableFilterByDate, "delete")
		var filterDate time.Time
		var filterText string
		switch window {
		case "sinceFilter":
			switch {
			// Пропускаем только Right/l для увеличения даты
			case key == gocui.KeyArrowRight || ch == customRight:
				filterDate, filterText = app.switchDate(app.sinceFilterDate, true)
			// Пропускаем только Left/h для уменьшения даты
			case key == gocui.KeyArrowLeft || ch == customLeft:
				filterDate, filterText = app.switchDate(app.sinceFilterDate, false)
			// На Del или Backspace отключаем фильтрацию
			case key == disableFilterByDate || key == gocui.KeyBackspace || key == gocui.KeyBackspace2:
				app.sinceDateFilterMode = false
				v.FrameColor = app.errorColor
				v.Clear()
				_, _ = fmt.Fprint(v, app.sinceFilterText)
				app.updateStatusFilterByDate()
				return
			// Игнорируем другие символы
			default:
				return
			}
			// Проверяем дату - значение ДО не может быть больше или равно текущей дате или значению ПОСЛЕ
			if filterDate.After(app.limitFilterDate.AddDate(0, 0, -1)) || filterDate.After(app.untilFilterDate.AddDate(0, 0, -1)) {
				return
			}
			// Изменяем значения в переменных и интерфейсе, включаем режим фильтрации и красим в зеленый
			app.sinceFilterDate = filterDate
			app.sinceFilterText = filterText
			v.Clear()
			_, _ = fmt.Fprint(v, app.sinceFilterText)
			app.sinceDateFilterMode = true
			v.FrameColor = app.selectedFrameColor
			app.updateStatusFilterByDate()
		case "untilFilter":
			switch {
			case key == gocui.KeyArrowRight || ch == customRight:
				filterDate, filterText = app.switchDate(app.untilFilterDate, true)
			case key == gocui.KeyArrowLeft || ch == customLeft:
				filterDate, filterText = app.switchDate(app.untilFilterDate, false)
			case key == disableFilterByDate || key == gocui.KeyBackspace || key == gocui.KeyBackspace2:
				app.untilDateFilterMode = false
				v.FrameColor = app.errorColor
				v.Clear()
				_, _ = fmt.Fprint(v, app.untilFilterText)
				app.updateStatusFilterByDate()
				return
			default:
				return
			}
			// Проверяем дату - значение ПОСЛЕ не может быть больше текущей даты ИЛИ меньше значения ДО
			if filterDate.After(app.limitFilterDate) || filterDate.Before(app.sinceFilterDate.AddDate(0, 0, 1)) {
				return
			}
			app.untilFilterDate = filterDate
			app.untilFilterText = filterText
			v.Clear()
			_, _ = fmt.Fprint(v, app.untilFilterText)
			app.untilDateFilterMode = true
			v.FrameColor = app.selectedFrameColor
			app.updateStatusFilterByDate()
		}
	})
}

// Функция для изменения даты
func (app *App) switchDate(inputDate time.Time, up bool) (time.Time, string) {
	var outDate time.Time
	if up {
		outDate = inputDate.AddDate(0, 0, 1)
	} else {
		outDate = inputDate.AddDate(0, 0, -1)
	}
	return outDate, outDate.Format("2006-01-02")
}

// Функция для определения цвета окна фильтра по дате - красный, если фильтр не активен (#95)
func (app *App) dateFilterFrameColor(enabled bool, selected bool) gocui.Attribute {
	if !enabled {
		return app.errorColor
	}
	if selected {
		return app.selectedFrameColor
	}
	return app.frameColor
}

// Функция для обновления всех параметров в статусе
func (app *App) updateStatus() {
	vStatus, err := app.gui.View("status")
	if err != nil {
		return
	}
	app.renderStatus(vStatus)
}

// Функция для отображения статуса (#97)
func (app *App) renderStatus(v *gocui.View) {
	help := ""
	key := strings.TrimSpace(config.Hotkeys.ShowHelp)
	if key != "" {
		help = "Help " + strings.ToUpper(key)
	}
	lines := statusInt(app.logViewCount)
	if lines == "" {
		lines = app.logViewCount
	}
	v.Clear()
	_, _ = fmt.Fprintf(v,
		" \033[36m▌\033[0m\033[36m STREAM\033[0m"+
			" \033[1mUpdate\033[0m %s"+
			" \033[2m·\033[0m\033[1m Lines\033[0m \033[33m%s\033[0m"+
			" \033[2m·\033[0m\033[1m Interval\033[0m \033[33m%ds\033[0m"+
			" \033[2m·\033[0m\033[1m Color\033[0m %s"+
			" \033[2m│\033[0m\033[1;36m FILTER\033[0m"+
			" \033[1mIgnore-case\033[0m %s"+
			" \033[2m·\033[0m\033[1m Date\033[0m %s"+
			" \033[2m·\033[0m\033[1m Priority\033[0m %s"+
			" \033[2m·\033[0m\033[1m Boot\033[0m %s\n",
		statusString(statusBool(app.autoScroll)),
		lines,
		app.logUpdateSeconds,
		statusString(statusBool(!app.colorModeDisable)),
		statusString(statusBool(app.ignoreCaseFilter)),
		statusString(app.filterByDateStatus),
		statusString(app.priorityLabel()),
		statusString(app.filterByBootStatus),
	)
	line := fmt.Sprintf(
		" \033[36m▌\033[0m\033[36m SSH\033[0m %s"+
			" \033[2m│\033[0m\033[36m DOCKER\033[0m"+
			" \033[1mContext\033[0m %s"+
			" \033[2m·\033[0m\033[1m Source\033[0m %s"+
			" \033[2m·\033[0m\033[1m Timestamp\033[0m %s"+
			" \033[2m│\033[0m\033[36m K8S\033[0m"+
			" \033[1mContext\033[0m %s"+
			" \033[2m·\033[0m\033[1m Namespace\033[0m %s"+
			" \033[2m·\033[0m\033[1m Pod\033[0m %s",
		statusString(app.sshStatus),
		statusString(app.dockerContext),
		statusString(app.dockerStreamLogsStatus),
		statusString(statusBool(app.timestampDocker)),
		statusString(app.kubernetesContext),
		statusString(app.kubernetesNamespaceStatus),
		statusString(app.kubernetesPreviousPods),
	)
	if help == "" {
		_, _ = fmt.Fprintln(v, line)
		return
	}
	width, _ := v.Size()
	padding := max(width-utf8.RuneCountInString(ansiEscape.ReplaceAllString(line, ""))-utf8.RuneCountInString(help), 1)
	_, _ = fmt.Fprintln(v, line+strings.Repeat(" ", padding)+"\033[2m"+help+"\033[0m")
}

// Функция для форматирования булевых значений в статусе (true -> on или false -> off)
func statusBool(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

// Функция для округления тысячных значений в статусе
func statusInt(value string) string {
	if before, ok := strings.CutSuffix(value, "000"); ok {
		return before + "K"
	}
	return value
}

// Функция для форматирования строковых значений в статусе
func statusString(value string) string {
	switch value {
	case "":
		return "\033[2m—\033[0m"
	case "true", "on":
		return "\033[32m" + "on" + "\033[0m" // Green (true -> on)
	case "false", "off":
		return "\033[2m" + "off" + "\033[0m" // Grey (false -> off)
	case "since", "until", "since & until":
		return "\033[32m" + value + "\033[0m" // Green (date)
	case "stream", "current", "all", "default", "debug", "Verbose":
		return "\033[2m" + value + "\033[0m" // Grey (dafault values)
	case "stdout", "info", "notice", "Information":
		return "\033[34m" + value + "\033[0m" // Blue
	case "warning", "warn", "previous", "json", "Warning":
		return "\033[33m" + value + "\033[0m" // Yellow
	case "stderr", "err", "crit", "alert", "emerg", "Error", "Critical":
		return "\033[31m" + value + "\033[0m" // Red
	default:
		return "\033[33m" + value + "\033[0m" // Yellow
	}
}

func (app *App) setStatusDateFilter() {
	switch {
	case app.sinceDateFilterMode && !app.untilDateFilterMode:
		app.filterByDateStatus = "since"
	case !app.sinceDateFilterMode && app.untilDateFilterMode:
		app.filterByDateStatus = "until"
	case app.sinceDateFilterMode && app.untilDateFilterMode:
		app.filterByDateStatus = "since & until"
	case !app.sinceDateFilterMode && !app.untilDateFilterMode:
		app.filterByDateStatus = "false"
	}
}

func (app *App) setStatusBootFilter() {
	switch app.journalBootPeriod {
	case "0":
		app.filterByBootStatus = "current"
	case "-1":
		app.filterByBootStatus = "previous"
	default:
		app.filterByBootStatus = app.journalBootPeriod
	}
}

// Приводит приоритет к каноническому значению syslog для фильтраци логов journald (включая алиасы Windows)
func normalizeJournalPriority(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug", "verbose":
		return "debug", true
	case "info", "information":
		return "info", true
	case "notice":
		return "notice", true
	case "warning", "warn":
		return "warning", true
	case "err", "error":
		return "err", true
	case "crit", "critical":
		return "crit", true
	case "alert":
		return "alert", true
	case "emerg":
		return "emerg", true
	default:
		return "", false
	}
}

// Определяет приоритет журнала (приоритет у переданного флага, по умолчанию значение из конфигурации)
func resolveJournalPriority(flagPassed bool, flagValue, configValue string) (string, error) {
	value := flagValue
	if !flagPassed && configValue != "" {
		value = configValue
	}
	priority, ok := normalizeJournalPriority(value)
	if !ok {
		if !flagPassed {
			return "debug", nil
		}
		return "", fmt.Errorf("priority %q not found: %w", value, ErrPriorityNotFound)
	}
	return priority, nil
}

// Определяет период загрузки системы (приоритет у переданного флага, по умолчанию значение из конфигурации)
func resolveJournalBoot(flagPassed bool, flagValue, configValue string) string {
	if flagPassed {
		return flagValue
	}
	if configValue != "" {
		return configValue
	}
	return flagValue
}

// Возвращает следующее значение периода загрузки системы для хоткея
func nextJournalBoot(current, initial string, initialSet bool) string {
	switch current {
	case "all":
		return "0"
	case "0":
		return "-1"
	case "-1":
		if initialSet {
			return initial
		}
		return "all"
	default:
		return "all"
	}
}

// Функция для обновления статуса работы фильтра по дате
func (app *App) updateStatusFilterByDate() {
	app.setStatusDateFilter()
	app.updateStatus()
	app.updateLogsView(false)
	app.forceWinEventReload()
	app.updateLogOutput(true)
}

// Функция для фильтрации всех списоков журналов
func (app *App) applyFilterList() {
	filter := strings.ToLower(app.filterListText)
	// Временные массивы для отфильтрованных журналов
	var filteredJournals []Journal
	var filteredLogFiles []Logfile
	var filteredDockerContainers []DockerContainers
	for _, j := range app.journalsNotFilter {
		if strings.Contains(strings.ToLower(j.name), filter) {
			filteredJournals = append(filteredJournals, j)
		}
	}
	for _, j := range app.logfilesNotFilter {
		if strings.Contains(strings.ToLower(j.name), filter) {
			filteredLogFiles = append(filteredLogFiles, j)
		}
	}
	for _, j := range app.dockerContainersNotFilter {
		if strings.Contains(strings.ToLower(j.name), filter) {
			filteredDockerContainers = append(filteredDockerContainers, j)
		}
	}
	// Сбрасываем индексы выбранного журнала для правильного позиционирования
	app.selectedJournal = 0
	app.selectedFile = 0
	app.selectedDockerContainer = 0
	app.startServices = 0
	app.startFiles = 0
	app.startDockerContainers = 0
	// Сохраняем отфильтрованные и отсортированные данные
	app.journals = filteredJournals
	app.logfiles = filteredLogFiles
	app.dockerContainers = filteredDockerContainers
	// Обновляем статус количества служб
	if !app.testMode {
		// Обновляем списки в интерфейсе
		app.updateServicesList()
		app.updateLogsList()
		app.updateDockerContainerList()
		v, _ := app.gui.View("services")
		// Обновляем счетчик в заголовке
		re := regexp.MustCompile(`\s\(.+\) >`)
		updateTitle := " (0) >"
		if len(app.journals) != 0 {
			updateTitle = " (" + strconv.Itoa(app.selectedJournal+1) + "/" + strconv.Itoa(len(app.journals)) + ") >"
		}
		v.Title = re.ReplaceAllString(v.Title, updateTitle)
		// Обновляем статус количества файлов
		v, _ = app.gui.View("varLogs")
		// Обновляем счетчик в заголовке
		re = regexp.MustCompile(`\s\(.+\) >`)
		updateTitle = " (0) >"
		if len(app.logfiles) != 0 {
			updateTitle = " (" + strconv.Itoa(app.selectedFile+1) + "/" + strconv.Itoa(len(app.logfiles)) + ") >"
		}
		v.Title = re.ReplaceAllString(v.Title, updateTitle)
		// Обновляем статус количества контейнеров
		v, _ = app.gui.View("docker")
		// Обновляем счетчик в заголовке
		re = regexp.MustCompile(`\s\(.+\) >`)
		updateTitle = " (0) >"
		if len(app.dockerContainers) != 0 {
			updateTitle = " (" + strconv.Itoa(app.selectedDockerContainer+1) + "/" + strconv.Itoa(len(app.dockerContainers)) + ") >"
		}
		v.Title = re.ReplaceAllString(v.Title, updateTitle)
	}
}

func (app *App) filterLine(line, mode, filter, exactFilter string, regex *regexp.Regexp) string {
	switch mode {
	case "fuzzy":
		return app.fuzzyFilter(line, filter)
	case "regex":
		return app.regexFilter(line, regex)
	default:
		return app.exactFilter(line, exactFilter)
	}
}

func (app *App) filterLines(input []string, mode, filter, exactFilter string, regex *regexp.Regexp) []string {
	workers := min(commandLineWorkers(), len(input))
	if workers <= 1 || len(input) < 2048 {
		output := make([]string, 0, len(input))
		for _, line := range input {
			if filtered := app.filterLine(line, mode, filter, exactFilter, regex); filtered != "" {
				output = append(output, filtered)
			}
		}
		return output
	}
	parts := make([][]string, workers)
	chunkSize := (len(input) + workers - 1) / workers
	var workerGroup sync.WaitGroup
	workerGroup.Add(workers)
	for worker := range workers {
		start := worker * chunkSize
		end := min(start+chunkSize, len(input))
		go func() {
			defer workerGroup.Done()
			part := make([]string, 0, end-start)
			for _, line := range input[start:end] {
				if filtered := app.filterLine(line, mode, filter, exactFilter, regex); filtered != "" {
					part = append(part, filtered)
				}
			}
			parts[worker] = part
		}()
	}
	workerGroup.Wait()
	outputSize := 0
	for _, part := range parts {
		outputSize += len(part)
	}
	output := make([]string, 0, outputSize)
	for _, part := range parts {
		output = append(output, part...)
	}
	return output
}

// Обновляем время загрузки журнала (#92)
func (app *App) updateDebugLoadTime() {
	app.debugLoadTime = time.Since(app.debugStartTime).Truncate(time.Millisecond).String()
}

// Функция для фильтрации записей текущего журнала + покраска
func (app *App) applyFilter(color bool) {
	app.logStateMutex.Lock()
	defer app.logStateMutex.Unlock()
	app.applyFilterLocked(color)
}

// Фильтрация и покраска при удерживаемой блокировке состояния вывода
func (app *App) applyFilterLocked(color bool) {
	filter := app.filterText
	var skip = false
	var size int
	var viewHeight int
	var err error
	if !app.testMode {
		v, err := app.gui.View("filter")
		if err != nil {
			return
		}
		if color {
			v.FrameColor = app.selectedFrameColor
		}
		// Если текст фильтра не менялся и позиция курсора не в самом конце журнала, то пропускаем фильтрацию и покраску при пролистывании
		vLogs, _ := app.gui.View("logs")
		_, viewHeight = vLogs.Size()
		size = app.logScrollPos + viewHeight + 1
		if app.lastFilterText == filter && app.lastFilterMode == app.selectFilterMode && size < len(app.filteredLogLines) {
			skip = true
		}
		// Фиксируем текущий текст и режим фильтра
		app.lastFilterText = filter
		app.lastFilterMode = app.selectFilterMode
	}
	// Фильтруем и красим, только если это не скроллинг
	if !skip {
		// Debug start color time
		// Фиксируем время начала покраски журнала
		// startTime := time.Now()
		// Если текст фильтра пустой или равен любому символу для regex, возвращяем вывод без фильтрации
		// ИЛИ если длинна текста меньше флага минального кол-ва символов фильтра, пропускаем фильтрацию
		if filter == "" || (filter == "." && app.selectFilterMode == "regex") || len(filter) < app.minSymbolFilter {
			app.filteredLogLines = append([]string(nil), app.currentLogLines...)
		} else {
			// Проверка регулярного выражения
			var regex *regexp.Regexp
			if app.selectFilterMode == "regex" {
				// Компилируем и проверяем регулярное выражение
				regex, err = compileFilterRegex(filter, app.ignoreCaseFilter)
				// В случае синтаксической ошибки регулярного выражения, красим окно красным цветом и завершаем цикл
				if err != nil && !app.testMode {
					v, _ := app.gui.View("filter")
					v.FrameColor = app.errorColor
					return
				}
				if err != nil && app.testMode {
					log.Print("Error: regex syntax")
					return
				}
			}
			app.filteredLogLines = app.filterLines(
				app.currentLogLines,
				app.selectFilterMode,
				filter,
				app.filterText,
				regex,
			)
		}
		// Если последняя строка не содержит пустую строку, то добавляем две пустые строки или одну по умолчанию
		if len(app.filteredLogLines) > 0 && app.filteredLogLines[len(app.filteredLogLines)-1] != "" {
			app.filteredLogLines = append(app.filteredLogLines, "", "")
		} else {
			app.filteredLogLines = append(app.filteredLogLines, "")
		}
		// Копируем данные после фильтрации в слайс для покраски
		app.coloredLogLines = make([]string, len(app.filteredLogLines))
		// Запускаем покраску, если она не отключена в конфигурации/флагом и не в тестовом режиме
		app.lazyColor = !app.colorModeDisable && !app.testMode
		if app.lazyColor {
			// Красим только видимое окно в updateLogsViewLocked (#92)
			app.logColored = make([]bool, len(app.filteredLogLines))
		} else {
			copy(app.coloredLogLines, app.filteredLogLines)
			app.logColored = nil
			// Покраска в тестовом режиме или при отключенной покраске
			if !app.colorModeDisable {
				app.coloredLogLines = app.mainColor(app.coloredLogLines)
			}
		}
		// Debug end color time
		// endTime := time.Since(startTime)
		// app.debugColorTime = endTime.Truncate(time.Millisecond).String()
	}
	// Debug: корректируем текущую позицию скролла, если размер массива стал меньше
	if size > len(app.coloredLogLines) {
		newScrollPos := len(app.coloredLogLines) - viewHeight
		app.logScrollPos = max(newScrollPos, 0)
	}
	// Обновляем автоскролл (всегда опускаем вывод в самый низ) для отображения отфильтрованных записей
	if !app.testMode {
		// Включаем автоскролл и сбрасываем позицию
		if !app.disableAutoScroll {
			app.autoScroll = true
		} else {
			app.autoScroll = false
		}
		app.updateStatus()
		app.logScrollPos = 0
		app.updateLogsViewLocked(true)
	}
}

// Функция фильтрации для точного поиска
func (app *App) exactFilter(line, exactFilter string) string {
	// Регистронезависимый поиск и покраска всех вхождений (#94)
	if app.ignoreCaseFilter {
		filterLower := strings.ToLower(exactFilter)
		lineLower := strings.ToLower(line)
		if !strings.Contains(lineLower, filterLower) {
			return ""
		}
		// Если смена регистра меняет длину строки (Unicode)
		if len(lineLower) != len(line) || len(filterLower) != len(exactFilter) {
			return strings.ReplaceAll(lineLower, filterLower, "\x1b[0;44m"+filterLower+"\033[0m")
		}
		var result strings.Builder
		result.Grow(len(line))
		last := 0
		// Ищем все вхождения без учета регистра
		for start := 0; ; {
			idx := strings.Index(lineLower[start:], filterLower)
			if idx == -1 {
				break
			}
			start += idx
			result.WriteString(line[last:start])
			result.WriteString("\x1b[0;44m")
			result.WriteString(line[start : start+len(exactFilter)])
			result.WriteString("\033[0m")
			last = start + len(exactFilter)
			start = last
		}
		result.WriteString(line[last:])
		return result.String()
	}
	// Режим по умолчанию
	if strings.Contains(line, exactFilter) {
		return strings.ReplaceAll(line, exactFilter, "\x1b[0;44m"+exactFilter+"\033[0m")
	}
	return ""
}

// Функция фильтрации для неточного поиска (параметры: строка из цикла и текст фильтрации)
func (app *App) fuzzyFilter(inputLine, filter string) string {
	// Разбиваем текст фильтра на массив из строк
	filterWords := strings.Fields(filter)
	// Опускаем регистр при фильтрации с использованием флага -i/--ignore-case-filter (#94)
	if app.ignoreCaseFilter {
		for i := range filterWords {
			filterWords[i] = strings.ToLower(filterWords[i])
		}
	}
	// Опускаем регистр текущей строки цикла при включенном игнорировании регистра (#94)
	lineLower := inputLine
	if app.ignoreCaseFilter {
		lineLower = strings.ToLower(inputLine)
	}
	var match = true
	// Проверяем, если строка не содержит хотя бы одно слово из фильтра, то пропускаем строку
	for _, word := range filterWords {
		if !strings.Contains(lineLower, word) {
			match = false
			break
		}
	}
	// Если строка подходит под фильтр, возвращаем ее с покраской
	if match {
		// Временные символы для обозначения начала и конца покраски найденных символов
		startColor := "►"
		endColor := "◄"
		originalLine := inputLine
		// Проходимся по всем словосочетаниям фильтра (массив через пробел) для позиционирования покраски
		for _, word := range filterWords {
			wordLower := word
			if app.ignoreCaseFilter {
				wordLower = strings.ToLower(word)
			}
			start := 0
			// Ищем все вхождения слова в строке с учетом регистра
			for {
				// Находим индекс вхождения с учетом регистра
				compareLine := originalLine[start:]
				if app.ignoreCaseFilter {
					compareLine = strings.ToLower(compareLine)
				}
				idx := strings.Index(compareLine, wordLower)
				if idx == -1 {
					break // Если больше нет вхождений, выходим
				}
				start += idx // корректируем индекс с учетом текущей позиции
				// Вставляем временные символы для покраски
				originalLine = originalLine[:start] + startColor + originalLine[start:start+len(word)] + endColor + originalLine[start+len(word):]
				// Сдвигаем индекс для поиска в оставшейся части строки
				start += len(startColor) + len(word) + len(endColor)
			}
		}
		// Заменяем временные символы на ANSI escape-последовательности
		originalLine = strings.ReplaceAll(originalLine, startColor, "\x1b[0;44m")
		originalLine = strings.ReplaceAll(originalLine, endColor, "\033[0m")
		return originalLine
	} else {
		return ""
	}
}

// Функция компиляции регулярного выражения для фильтрации в режиме regex
func compileFilterRegex(filter string, ignoreCase bool) (*regexp.Regexp, error) {
	// Добавляем флаг для игнорирования регистра (#94)
	if ignoreCase {
		filter = "(?i)" + filter
	}
	return regexp.Compile(filter)
}

// Функция фильтрации с использованием регулярных выражений (параметры: строка из цикла и скомпилированное регулярное выражение)
func (app *App) regexFilter(inputLine string, regex *regexp.Regexp) string {
	// Проверяем, что строка подходит под регулярное выражение
	if regex.MatchString(inputLine) {
		// Находим все найденные совпадени
		// matches := regex.FindAllString(inputLine, -1)
		// Находим первое совпадение (FindString вместо FindAllString для экономии памяти)
		match := regex.FindString(inputLine)
		// Красим только первое найденное совпадение
		// inputLine = strings.ReplaceAll(inputLine, matches[0], "\x1b[0;44m"+matches[0]+"\033[0m")
		inputLine = strings.ReplaceAll(inputLine, match, "\x1b[0;44m"+match+"\033[0m")
		return inputLine
	} else {
		return ""
	}
}

const (
	commandReadSize   = 256 * 1024
	commandBatchLines = 512
)

func tailBytes(input []byte, maxLines int) []byte {
	if maxLines <= 0 || len(input) == 0 {
		return nil
	}
	remaining := maxLines
	index := len(input) - 1
	if input[index] == '\n' {
		index--
	}
	for ; index >= 0; index-- {
		if input[index] != '\n' {
			continue
		}
		remaining--
		if remaining == 0 {
			return input[index+1:]
		}
	}
	return input
}

// readLastLines uses offset reads from the end of a regular file, avoiding a
// tail subprocess and avoiding reads of old data that cannot reach the screen.
func readLastLines(path string, maxLines int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 || maxLines <= 0 {
		return nil, nil
	}

	const blockSize int64 = 1024 * 1024
	reader := iouring.NewFileReaderAt(file)
	defer func() { _ = reader.Close() }()
	chunks := make([][]byte, 0, 4)
	totalSize := 0
	newlineCount := 0
	end := info.Size()

	for end > 0 && newlineCount <= maxLines {
		start := max(end-blockSize, 0)
		chunk := make([]byte, int(end-start))
		n, readErr := reader.ReadAt(chunk, start)
		if n > 0 {
			chunk = chunk[:n]
			chunks = append(chunks, chunk)
			totalSize += n
			newlineCount += bytes.Count(chunk, []byte{'\n'})
		}
		end = start
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return nil, readErr
			}
			break
		}
	}

	output := make([]byte, 0, totalSize)
	for _, chunk := range slices.Backward(chunks) {
		output = append(output, chunk...)
	}
	return tailBytes(output, maxLines), nil
}

// Читает содержимое локального файла начиная с указанного смещения (offset) через io_uring, чтобы в tail-режиме дочитывать только новые дописанные байты (#91)
func readFromOffset(path string, offset int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if offset < 0 {
		offset = 0
	}
	if offset >= info.Size() {
		return nil, nil
	}
	reader := iouring.NewFileReaderAt(file)
	defer func() { _ = reader.Close() }()
	buffer := make([]byte, int(info.Size()-offset))
	n, readErr := reader.ReadAt(buffer, offset)
	if n > 0 {
		buffer = buffer[:n]
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	return buffer, nil
}

// ---------------------------------------- cli ----------------------------------------

type commandLineBatch struct {
	sequence uint64
	lines    []string
}

type commandLineReadResult struct {
	lines int
	err   error
}

func commandLineWorkers() int {
	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		return 1
	}
	return min(workers, 32)
}

func readCommandLineBatches(ctx context.Context, jobs chan<- commandLineBatch) commandLineReadResult {
	defer close(jobs)
	reader := iouring.NewStdinReader()
	defer func() { _ = reader.Close() }()

	readBuffer := make([]byte, commandReadSize)
	pending := make([]byte, 0, commandReadSize)
	batch := make([]string, 0, commandBatchLines)
	var sequence uint64
	totalLines := 0

	sendBatch := func() bool {
		if len(batch) == 0 {
			return true
		}
		job := commandLineBatch{sequence: sequence, lines: batch}
		select {
		case jobs <- job:
			sequence++
			batch = make([]string, 0, commandBatchLines)
			return true
		case <-ctx.Done():
			return false
		}
	}

	for {
		n, readErr := reader.Read(readBuffer)
		if n > 0 {
			searchStart := len(pending)
			pending = append(pending, readBuffer[:n]...)
			lineStart := 0
			for i := searchStart; i < len(pending); i++ {
				if pending[i] != '\n' {
					continue
				}
				lineEnd := i
				if lineEnd > lineStart && pending[lineEnd-1] == '\r' {
					lineEnd--
				}
				batch = append(batch, string(pending[lineStart:lineEnd]))
				totalLines++
				lineStart = i + 1
				if len(batch) == commandBatchLines && !sendBatch() {
					return commandLineReadResult{lines: totalLines, err: ctx.Err()}
				}
			}
			if lineStart > 0 {
				remaining := copy(pending, pending[lineStart:])
				pending = pending[:remaining]
			}
			// Flush complete lines from every read. Slow producers therefore get
			// output immediately, while fast sources still arrive in large batches.
			if !sendBatch() {
				return commandLineReadResult{lines: totalLines, err: ctx.Err()}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return commandLineReadResult{lines: totalLines, err: readErr}
			}
			break
		}
	}

	if len(pending) > 0 {
		if pending[len(pending)-1] == '\r' {
			pending = pending[:len(pending)-1]
		}
		batch = append(batch, string(pending))
		totalLines++
	}
	if !sendBatch() {
		return commandLineReadResult{lines: totalLines, err: ctx.Err()}
	}
	return commandLineReadResult{lines: totalLines}
}

func (app *App) processCommandLine(transform func(string) string, color bool) {
	stat, err := os.Stdin.Stat()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	if stat.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprintln(os.Stderr, "No data. Use pipe to transfer data.")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workers := commandLineWorkers()
	jobs := make(chan commandLineBatch, workers*2)
	results := make(chan commandLineBatch, workers*2)
	readDone := make(chan commandLineReadResult, 1)

	go func() {
		readDone <- readCommandLineBatches(ctx, jobs)
	}()

	var workerGroup sync.WaitGroup
	workerGroup.Add(workers)
	for range workers {
		go func() {
			defer workerGroup.Done()
			for job := range jobs {
				output := make([]string, 0, len(job.lines))
				for _, line := range job.lines {
					if transform != nil {
						line = transform(line)
						if line == "" {
							continue
						}
					}
					if color {
						line = app.lineColor(line)
					}
					output = append(output, line)
				}
				job.lines = output
				select {
				case results <- job:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		workerGroup.Wait()
		close(results)
	}()

	output := bufio.NewWriterSize(os.Stdout, 1024*1024)
	nextSequence := uint64(0)
	pendingResults := make(map[uint64][]string, workers)
	var outputErr error
	writeLines := func(lines []string) {
		if outputErr != nil {
			return
		}
		for _, line := range lines {
			if _, outputErr = output.WriteString(line); outputErr != nil {
				cancel()
				return
			}
			if outputErr = output.WriteByte('\n'); outputErr != nil {
				cancel()
				return
			}
		}
		// Bound latency for producers that deliver one or a few lines at a time.
		if outputErr = output.Flush(); outputErr != nil {
			cancel()
		}
	}

	for result := range results {
		pendingResults[result.sequence] = result.lines
		for {
			lines, ok := pendingResults[nextSequence]
			if !ok {
				break
			}
			delete(pendingResults, nextSequence)
			writeLines(lines)
			nextSequence++
		}
	}
	_ = output.Flush()
	var readResult commandLineReadResult
	if outputErr == nil {
		readResult = <-readDone
	} else {
		// Do not wait on a slow upstream after the downstream side of the pipe
		// has closed. Process exit will cancel an in-flight kernel read.
		select {
		case readResult = <-readDone:
		default:
			return
		}
	}
	if readResult.err != nil && !errors.Is(readResult.err, context.Canceled) {
		fmt.Fprintln(os.Stderr, readResult.err)
	} else if readResult.lines == 0 {
		fmt.Fprintln(os.Stderr)
	}
	if outputErr != nil && !errors.Is(outputErr, syscall.EPIPE) {
		fmt.Fprintln(os.Stderr, outputErr)
	}
}

// -e/--command-exact
func (app *App) commandLineExact(filter string, color bool) {
	app.processCommandLine(func(line string) string {
		return app.filterLine(line, "exact", filter, filter, nil)
	}, color)
}

// -f/--command-fuzzy
func (app *App) commandLineFuzzy(filter string, color bool) {
	app.processCommandLine(func(line string) string {
		return app.fuzzyFilter(line, filter)
	}, color)
}

// -r/--command-regex
func (app *App) commandLineRegex(regex *regexp.Regexp, color bool) {
	app.processCommandLine(func(line string) string {
		return app.regexFilter(line, regex)
	}, color)
}

// ---------------------------------------- Color/Highlight ----------------------------------------

// Функция для покраски вывода в режиме командной строки
func (app *App) commandLineColor(fromFilter bool) {
	if !fromFilter {
		app.processCommandLine(nil, true)
		return
	}
	output := bufio.NewWriterSize(os.Stdout, 1024*1024)
	for _, line := range app.mainColor(app.coloredLogLines) {
		_, _ = output.WriteString(line)
		_ = output.WriteByte('\n')
	}
	_ = output.Flush()
}

// (1) Основная функция покраски
func (app *App) mainColor(inputText []string) []string {
	colorLogLines := make([]string, len(inputText))
	if len(inputText) == 0 {
		return colorLogLines
	}

	workers := min(commandLineWorkers(), len(inputText))
	if workers == 1 {
		for i, line := range inputText {
			colorLogLines[i] = app.lineColor(line)
		}
		return colorLogLines
	}

	// Give each worker a contiguous range. This removes the large per-line task
	// channel and WaitGroup traffic while retaining deterministic output order.
	chunkSize := (len(inputText) + workers - 1) / workers
	var wg sync.WaitGroup
	wg.Add(workers)
	for worker := range workers {
		start := worker * chunkSize
		end := min(start+chunkSize, len(inputText))
		go func() {
			defer wg.Done()
			for index := start; index < end; index++ {
				colorLogLines[index] = app.lineColor(inputText[index])
			}
		}()
	}
	wg.Wait()
	return colorLogLines
}

// (2) Функция для покраски строк
func (app *App) lineColor(inputLine string) string {
	// Если строка пустая, пропускаем ее сразу
	if inputLine == "" {
		return ""
	}
	var colorLine string
	var filterColor = false
	// Извлекаем название контейнера в логах стека compose
	var containerName string
	if app.lastContainerizationSystem == "compose" {
		// Исключаем строку с делиметром
		if !strings.HasPrefix(inputLine, "⎯") {
			// Извлекаем название контейнера
			splitLine := strings.SplitN(inputLine, "] ", 2)
			if len(splitLine) >= 2 {
				containerName = splitLine[0]
				// Удаляем первый индекс из названия контейнера (квадратная открывающиеся скобка)
				if len(containerName) > 0 {
					containerName = containerName[1:]
				}
				// Удаляем название контейнера из покраски
				inputLine = splitLine[1]
			}
		}
	}
	// Разбиваем строку по пробелам, сохраняя их
	words := strings.Split(inputLine, " ")
	var colorLineBuilder strings.Builder
	for i, word := range words {
		// Исключаем строки с покраской при поиске (Background)
		if strings.Contains(word, "\x1b[0;44m") {
			filterColor = true
		}
		// Красим слово в функции
		if !filterColor {
			word = app.wordColor(word)
		}
		// Возобновляем покраску
		if strings.Contains(word, "\033[0m") {
			filterColor = false
		}
		// Добавляем слово обратно с пробелами
		if i != len(words)-1 {
			colorLineBuilder.WriteString(word + " ")
		} else {
			colorLineBuilder.WriteString(word)
		}
	}
	colorLine += colorLineBuilder.String()
	// (2.1) Добавляем желтую покраску для JSON строк (двойные кавычки и фигурные скобок)
	colorLine = strings.ReplaceAll(colorLine, "\"", "\033[33m\"\033[0m")
	colorLine = strings.ReplaceAll(colorLine, "{", "\033[33m{\033[0m")
	colorLine = strings.ReplaceAll(colorLine, "}", "\033[33m}\033[0m")
	// Словосочетания-исключения для ошибок
	colorLine = strings.ReplaceAll(colorLine, "Not found", "\033[31mNot found\033[0m")
	colorLine = strings.ReplaceAll(colorLine, "not found", "\033[31mnot found\033[0m")
	colorLine = strings.ReplaceAll(colorLine, "Bad request", "\033[31mBad request\033[0m")
	colorLine = strings.ReplaceAll(colorLine, "bad request", "\033[31mbad request\033[0m")
	// Возвращяем название контейнера с уникальной покраской
	if app.lastContainerizationSystem == "compose" && containerName != "" {
		if app.uniquePrefixColorMap[strings.TrimSpace(containerName)] != "" {
			return "[" + app.uniquePrefixColorMap[strings.TrimSpace(containerName)] + containerName + "\033[0m" + "] " + colorLine
		} else {
			return "[" + containerName + "] " + colorLine
		}
	} else {
		return colorLine
	}
}

// Игнорируем регистр и проверяем, что слово окружено не буквами и цифрами
func (app *App) replaceWordLower(word, keyword, color string) string {
	cacheKey := strings.ToLower(keyword)
	cached, ok := app.wordRegexes.Load(cacheKey)
	if !ok {
		compiled := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(keyword) + `\b`)
		cached, _ = app.wordRegexes.LoadOrStore(cacheKey, compiled)
	}
	re := cached.(*regexp.Regexp)
	return re.ReplaceAllStringFunc(word, func(match string) string {
		// Если цвет содержит фон, то добавляем отступы
		if strings.Contains(color, "30m") {
			return color + " " + match + " " + "\033[0m"
		} else {
			return color + match + "\033[0m"
		}
	})
}

// Поиск пользователей
func (app *App) containsUser(searchWord string) bool {
	if app.userNameSet != nil {
		_, ok := app.userNameSet[searchWord]
		return ok
	}
	return slices.Contains(app.userNameArray, searchWord)
}

// Покраска url путей
func (app *App) urlPathColor(cleanedWord string) string {
	// Используем Builder для объединения строк
	var sb strings.Builder
	// Начинаем с желтого цвета
	sb.WriteString("\033[33m")
	for _, char := range cleanedWord {
		switch {
		// Пурпурный цвет для символов и возвращяем желтый
		case char == '/' || char == '?' || char == '&' || char == '=' || char == ':' || char == '.':
			sb.WriteString("\033[35m")
			sb.WriteRune(char)
			sb.WriteString("\033[33m")
		// Синий цвет для цифр
		// case unicode.IsDigit(char):
		case char >= '0' && char <= '9':
			sb.WriteString("\033[34m")
			sb.WriteRune(char)
			sb.WriteString("\033[33m")
		default:
			sb.WriteRune(char)
		}
	}
	// Сброс цвета
	sb.WriteString("\033[0m")
	return sb.String()
}

func (app *App) intColor(inputString string) string {
	var colored strings.Builder
	// Флаги, для фиксации нахождения внутри числа/символа или нет
	inNumber := false
	inSymbol := false
	for _, char := range inputString {
		switch {
		case char >= '0' && char <= '9':
			// Если это цифра и мы еще не в числе, открываем цвет
			if !inNumber {
				colored.WriteString("\033[34m")
				inNumber = true
			}
		case char == '/' || char == ':' || char == '.' || char == '-' || char == '+' || char == '%':
			// Красим символы
			colored.WriteString("\033[35m")
			inSymbol = true
			inNumber = false
		default:
			// Если это не цифра и до этого было число, закрываем цвет
			if inNumber {
				inNumber = false
			}
			// Для всех других символов
			colored.WriteString("\033[0m")
		}
		// Добавляем символ в результат
		colored.WriteRune(char)
		// Закрываем цвет для символа
		if inSymbol {
			colored.WriteString("\033[0m")
			inSymbol = false
		}
	}
	// Закрываем цвет, если строка закончилась на числе
	if inNumber {
		colored.WriteString("\033[0m")
	}
	return colored.String()
}

// Проверка string на int и конвертация в int
func parseStringToInt(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return 0, false
		}
	}
	num, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return num, true
}

// (3) Функция для покраски словосочетаний
func (app *App) wordColor(inputWord string) string {
	// Опускаем регистр слова
	inputWordLower := strings.ToLower(inputWord)
	// Значение по умолчанию
	var coloredWord = inputWord
	switch {
	// Проверяем длинну символов на минимальную длинну или пропускаем покраску
	case len(inputWord) <= 3:
		// Исключения для вхождений длинной в 3 символа
		switch {
		case strings.Contains(inputWord, "GET"):
			coloredWord = app.replaceWordLower(inputWord, "GET", "\033[42m\033[30m")
		case strings.Contains(inputWord, "PUT"):
			coloredWord = strings.ReplaceAll(inputWord, "PUT", "\033[45m\033[30m PUT \033[0m")
		case strings.Contains(inputWord, "INF"):
			coloredWord = strings.ReplaceAll(inputWord, "INF", "\033[46m\033[30m INF \033[0m")
		case strings.Contains(inputWord, "WRN"):
			coloredWord = strings.ReplaceAll(inputWord, "WRN", "\033[43m\033[30m WRN \033[0m")
		case strings.Contains(inputWord, "ERR"):
			coloredWord = strings.ReplaceAll(inputWord, "ERR", "\033[41m\033[30m ERR \033[0m")
		default:
			// Проверяем вхождение символов на цифры
			inputInt, isInt := parseStringToInt(inputWord)
			if isInt {
				// Проверяем HTTP статус кодов ответов по стандарту Mozilla
				switch {
				case inputInt >= 200 && inputInt <= 208:
					coloredWord = strings.ReplaceAll(inputWord, inputWord, "\033[42m\033[30m "+inputWord+" \033[0m")
				case inputInt >= 300 && inputInt <= 308:
					coloredWord = strings.ReplaceAll(inputWord, inputWord, "\033[43m\033[30m "+inputWord+" \033[0m")
				case inputInt >= 400 && inputInt <= 431 || inputInt >= 500 && inputInt <= 511:
					coloredWord = strings.ReplaceAll(inputWord, inputWord, "\033[41m\033[30m "+inputWord+" \033[0m")
				default:
					// Красим цифры стандартно
					coloredWord = strings.ReplaceAll(inputWord, inputWord, "\033[34m"+inputWord+"\033[0m")
				}
			} else if app.integersInputRegex.MatchString(inputWord) {
				// Красим цифры по функции
				coloredWord = app.intColor(inputWord)
				return coloredWord
			}
		}
	// URL
	case strings.Contains(inputWord, "http://"):
		cleanedWord := app.trimHttpRegex.ReplaceAllString(inputWord, "")
		coloredChars := app.urlPathColor(cleanedWord)
		// Красный для http
		coloredWord = strings.ReplaceAll(inputWord, "http://"+cleanedWord, "\033[31mhttp\033[35m://"+coloredChars)
	case strings.Contains(inputWord, "https://"):
		cleanedWord := app.trimHttpsRegex.ReplaceAllString(inputWord, "")
		coloredChars := app.urlPathColor(cleanedWord)
		// Зеленый для https
		coloredWord = strings.ReplaceAll(inputWord, "https://"+cleanedWord, "\033[32mhttps\033[35m://"+coloredChars)
	// UNIX file paths and HTTP endpoints
	case strings.HasPrefix(inputWord, "/") || strings.HasPrefix(inputWord, "\"/") || strings.HasPrefix(inputWord, "~/") || strings.HasPrefix(inputWord, "./"):
		// Красим символы разделителя путей в пурпурный и возвращяем цвет
		coloredWord = strings.ReplaceAll(inputWord, "/", "\033[35m"+"/"+"\033[33m")
		// Начало query параметров для HTTP путей
		coloredWord = strings.ReplaceAll(coloredWord, "?", "\033[35m"+"?"+"\033[33m")
		// Разделитель параметров
		coloredWord = strings.ReplaceAll(coloredWord, "&", "\033[35m"+"&"+"\033[33m")
		// Разделитель для ключей и их значений в параметрах
		coloredWord = strings.ReplaceAll(coloredWord, "=", "\033[35m"+"="+"\033[33m")
		// Закрываем цвет
		coloredWord += "\033[0m"
		// Красим префиксы
		switch {
		case strings.HasPrefix(inputWord, "~/"):
			coloredWord = strings.Replace(coloredWord, "~", "\033[33m~\033[0m", 1)
		case strings.HasPrefix(inputWord, "./"):
			coloredWord = strings.Replace(coloredWord, ".", "\033[33m.\033[0m", 1)
		}
	// UNIX processes
	case app.syslogUnitRegex.MatchString(inputWord):
		unitSplit := strings.Split(inputWord, "[")
		unitName := unitSplit[0]
		unitId := strings.ReplaceAll(unitSplit[1], "]:", "")
		coloredWord = strings.ReplaceAll(inputWord, inputWord, "\033[36m"+unitName+"\033[0m"+"\033[33m"+"["+"\033[0m"+"\033[34m"+unitId+"\033[0m"+"\033[33m"+"]"+"\033[0m"+":")
	case strings.HasPrefix(inputWordLower, "kernel:"):
		coloredWord = app.replaceWordLower(inputWord, "kernel", "\033[36m")
	case strings.HasPrefix(inputWordLower, "rsyslogd:"):
		coloredWord = app.replaceWordLower(inputWord, "rsyslogd", "\033[36m")
	case strings.HasPrefix(inputWordLower, "sudo:"):
		coloredWord = app.replaceWordLower(inputWord, "sudo", "\033[36m")
	// HTTP методы запроса
	case strings.Contains(inputWord, "GET"):
		coloredWord = app.replaceWordLower(inputWord, "GET", "\033[42m\033[30m")
	case strings.Contains(inputWord, "POST"):
		coloredWord = app.replaceWordLower(inputWord, "POST", "\033[43m\033[30m")
	case strings.Contains(inputWord, "PUT"):
		coloredWord = app.replaceWordLower(inputWord, "PUT", "\033[45m\033[30m")
	case strings.Contains(inputWord, "PATCH"):
		coloredWord = app.replaceWordLower(inputWord, "PATCH", "\033[45m\033[30m")
	case strings.Contains(inputWord, "TRACE"):
		coloredWord = app.replaceWordLower(inputWord, "TRACE", "\033[45m\033[30m")
	case strings.Contains(inputWord, "OPTIONS"):
		coloredWord = app.replaceWordLower(inputWord, "OPTIONS", "\033[45m\033[30m")
	case strings.Contains(inputWord, "CONNECT"):
		coloredWord = app.replaceWordLower(inputWord, "CONNECT", "\033[42m\033[30m")
	case strings.Contains(inputWord, "DELETE"):
		coloredWord = app.replaceWordLower(inputWord, "DELETE", "\033[41m\033[30m")
	// СТАТУСЫ в верхнем регистре
	case strings.Contains(inputWord, "DONE"):
		coloredWord = app.replaceWordLower(inputWord, "DONE", "\033[42m\033[30m")
	case strings.Contains(inputWord, "WARNING"):
		coloredWord = app.replaceWordLower(inputWord, "WARNING", "\033[43m\033[30m")
	case strings.Contains(inputWord, "WARN"):
		coloredWord = app.replaceWordLower(inputWord, "WARN", "\033[43m\033[30m")
	case strings.Contains(inputWord, "WRN"):
		coloredWord = app.replaceWordLower(inputWord, "WRN", "\033[43m\033[30m")
	case strings.Contains(inputWord, "DEBUG"):
		coloredWord = app.replaceWordLower(inputWord, "DEBUG", "\033[46m\033[30m")
	case strings.Contains(inputWord, "INFO"):
		coloredWord = app.replaceWordLower(inputWord, "INFO", "\033[46m\033[30m")
	case strings.Contains(inputWord, "INF"):
		coloredWord = app.replaceWordLower(inputWord, "INF", "\033[46m\033[30m")
	case strings.Contains(inputWord, "NOTICE"):
		coloredWord = app.replaceWordLower(inputWord, "NOTICE", "\033[46m\033[30m")
	case strings.Contains(inputWord, "ERROR"):
		coloredWord = app.replaceWordLower(inputWord, "ERROR", "\033[41m\033[30m")
	case strings.Contains(inputWord, "ERR"):
		coloredWord = app.replaceWordLower(inputWord, "ERR", "\033[41m\033[30m")
	case strings.Contains(inputWord, "CRITICAL"):
		coloredWord = app.replaceWordLower(inputWord, "CRITICAL", "\033[41m\033[30m")
	case strings.Contains(inputWord, "CRIT"):
		coloredWord = app.replaceWordLower(inputWord, "CRIT", "\033[41m\033[30m")
	case strings.Contains(inputWord, "ALERT"):
		coloredWord = app.replaceWordLower(inputWord, "ALERT", "\033[41m\033[30m")
	case strings.Contains(inputWord, "EMERGENCY"):
		coloredWord = app.replaceWordLower(inputWord, "EMERGENCY", "\033[41m\033[30m")
	case strings.Contains(inputWord, "EMERG"):
		coloredWord = app.replaceWordLower(inputWord, "EMERG", "\033[41m\033[30m")
	case strings.Contains(inputWord, "FAILURE"):
		coloredWord = app.replaceWordLower(inputWord, "FAILURE", "\033[41m\033[30m")
	case strings.Contains(inputWord, "FAIL"):
		coloredWord = app.replaceWordLower(inputWord, "FAIL", "\033[41m\033[30m")
	case strings.Contains(inputWord, "FATAL"):
		coloredWord = app.replaceWordLower(inputWord, "FATAL", "\033[41m\033[30m")
	// --- ПРЕДУПРЕЖДЕНИЯ --- желтый [33m]
	// Известные имена (hostname и username)
	case strings.Contains(inputWord, app.hostName):
		coloredWord = strings.ReplaceAll(inputWord, app.hostName, ""+app.hostName+"\033[0m")
	case strings.Contains(inputWord, app.userName):
		coloredWord = strings.ReplaceAll(inputWord, app.userName, "\033[33m"+app.userName+"\033[0m")
	// Список пользователей из passwd
	case app.containsUser(inputWord):
		coloredWord = app.replaceWordLower(inputWord, inputWord, "\033[33m")
	case strings.Contains(inputWordLower, "warn"):
		words := []string{"warnings", "warning", "warn"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[33m")
				break
			}
		}
	case strings.Contains(inputWordLower, "restart") && !app.colorActionsDisable:
		words := []string{"restarting", "restarted", "restart"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[33m")
				break
			}
		}
	case strings.Contains(inputWordLower, "reconnect") && !app.colorActionsDisable:
		words := []string{"reconnection", "reconnected", "reconnecting", "reconnect"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[33m")
				break
			}
		}
	case strings.Contains(inputWordLower, "retr") && !app.colorActionsDisable:
		words := []string{"retries", "retried", "retrying", "retry"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[33m")
				break
			}
		}
	// Update delimiter
	case strings.Contains(inputWord, "⎯"):
		coloredWord = strings.ReplaceAll(inputWord, inputWord, "\033[35m"+inputWord+"\033[0m")
	// Исключения для зеленого
	case strings.Contains(inputWordLower, "unblock"):
		words := []string{"unblocking", "unblocked", "unblock"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	// --- ОШИБКИ --- красный [31m]
	case strings.Contains(inputWordLower, "err"):
		words := []string{"stderr", "errors", "error", "erro", "err"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "dis"):
		words := []string{"disconnected", "disconnection", "disconnects", "disconnect", "disabled", "disabling", "disable"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "crash"):
		words := []string{"crashed", "crashing", "crash"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "delet"):
		words := []string{"deletion", "deleted", "deleting", "deletes", "delete"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "remov"):
		words := []string{"removing", "removed", "removes", "remove"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "stop"):
		words := []string{"stopping", "stopped", "stoped", "stops", "stop"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "invalid"):
		words := []string{"invalidation", "invalidating", "invalidated", "invalidate", "invalid"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "abort"):
		words := []string{"aborted", "aborting", "abort"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "block"):
		words := []string{"blocked", "blocker", "blocking", "blocks", "block"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "activ"):
		words := []string{"inactive", "deactivated", "deactivating", "deactivate"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "exit"):
		words := []string{"exited", "exiting", "exits", "exit"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "crit"):
		words := []string{"critical", "critic", "crit"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "fail"):
		words := []string{"failed", "failure", "failing", "fails", "fail"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "fatal"):
		words := []string{"fatality", "fataling", "fatals", "fatal"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "clos"):
		words := []string{"closed", "closing", "close"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "drop"):
		words := []string{"dropped", "droping", "drops", "drop"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "panic"):
		words := []string{"panicked", "panics", "panic"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "emerg"):
		words := []string{"emergency", "emerg"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "reject"):
		words := []string{"rejecting", "rejection", "rejected", "reject"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "refus"):
		words := []string{"refusing", "refused", "refuses", "refuse"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[31m")
				break
			}
		}
	case strings.Contains(inputWordLower, "unhealth"):
		coloredWord = app.replaceWordLower(inputWord, "unhealth", "\033[31m")
	case strings.Contains(inputWordLower, "unstable"):
		coloredWord = app.replaceWordLower(inputWord, "unstable", "\033[31m")
	case strings.Contains(inputWordLower, "unavailable"):
		coloredWord = app.replaceWordLower(inputWord, "unavailable", "\033[31m")
	case strings.Contains(inputWordLower, "unknown"):
		coloredWord = app.replaceWordLower(inputWord, "unknown", "\033[31m")
	case strings.Contains(inputWordLower, "unsuccessful"):
		coloredWord = app.replaceWordLower(inputWord, "unsuccessful", "\033[31m")
	case strings.Contains(inputWordLower, "unauthorized"):
		coloredWord = app.replaceWordLower(inputWord, "unauthorized", "\033[31m")
	case strings.Contains(inputWordLower, "forbidden"):
		coloredWord = app.replaceWordLower(inputWord, "forbidden", "\033[31m")
	case strings.Contains(inputWordLower, "conflict"):
		coloredWord = app.replaceWordLower(inputWord, "conflict", "\033[31m")
	case strings.Contains(inputWordLower, "false"):
		coloredWord = app.replaceWordLower(inputWord, "false", "\033[31m")
	case strings.Contains(inputWordLower, "null"):
		coloredWord = app.replaceWordLower(inputWord, "null", "\033[31m")
	case strings.Contains(inputWordLower, "nil"):
		coloredWord = app.replaceWordLower(inputWord, "nil", "\033[31m")
	case strings.Contains(inputWordLower, "none"):
		coloredWord = app.replaceWordLower(inputWord, "none", "\033[31m")
	// --- УСПЕХ --- зеленый [32m]
	case strings.Contains(inputWordLower, "succe"):
		words := []string{"successfully", "successful", "succeeded", "succeed", "success"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "complet"):
		words := []string{"completed", "completing", "completion", "completes", "complete"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "accept"):
		words := []string{"accepted", "accepting", "acception", "acceptance", "acceptable", "acceptably", "accepte", "accepts", "accept"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "connect"):
		words := []string{"connected", "connecting", "connection", "connects", "connect"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "finish"):
		words := []string{"finished", "finishing", "finish"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "start"):
		words := []string{"started", "starting", "startup", "start"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "enable"):
		words := []string{"enabled", "enables", "enable"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "allow"):
		words := []string{"allowed", "allowing", "allow"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "pass"):
		words := []string{"passed", "passing"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[32m")
				break
			}
		}
	case strings.Contains(inputWordLower, "ready"):
		coloredWord = app.replaceWordLower(inputWord, "ready", "\033[32m")
	case strings.Contains(inputWordLower, "available"):
		coloredWord = app.replaceWordLower(inputWord, "available", "\033[32m")
	case strings.Contains(inputWordLower, "running"):
		coloredWord = app.replaceWordLower(inputWord, "running", "\033[32m")
	case strings.Contains(inputWordLower, "installed"):
		coloredWord = app.replaceWordLower(inputWord, "installed", "\033[32m")
	case strings.Contains(inputWordLower, "true"):
		coloredWord = app.replaceWordLower(inputWord, "true", "\033[32m")
	case strings.Contains(inputWordLower, "done"):
		coloredWord = app.replaceWordLower(inputWord, "done", "\033[32m")
	// Цифры - голубой [34m] + пурпурный [35m]
	// Byte (0x04)
	case app.hexByteRegex.MatchString(inputWord):
		coloredWord = app.hexByteRegex.ReplaceAllStringFunc(inputWord, func(match string) string {
			colored := ""
			var coloredSb5765 strings.Builder
			for _, char := range match {
				if char == 'x' {
					coloredSb5765.WriteString("\033[35m" + string(char) + "\033[0m")
				} else {
					coloredSb5765.WriteString("\033[34m" + string(char) + "\033[0m")
				}
			}
			colored += coloredSb5765.String()
			return colored
		})
	// DateTime
	case app.dateTimeRegex.MatchString(inputWord):
		coloredWord = app.dateTimeRegex.ReplaceAllStringFunc(inputWord, func(match string) string {
			colored := ""
			var coloredSb5778 strings.Builder
			for _, char := range match {
				if char == '-' || char == '.' || char == ':' || char == '+' || char == 'T' || char == 'Z' {
					// Пурпурный для символов
					coloredSb5778.WriteString("\033[35m" + string(char) + "\033[0m")
				} else {
					// Синий для цифр
					coloredSb5778.WriteString("\033[34m" + string(char) + "\033[0m")
				}
			}
			colored += coloredSb5778.String()
			return colored
		})
	// Integers
	case app.integersInputRegex.MatchString(inputWord):
		coloredWord = app.intColor(inputWord)
		return coloredWord
	// --- ДЕЙСТВИЯ --- синий [36m]
	// Отключаем покраску действий
	case app.colorActionsDisable:
		break
	case strings.Contains(inputWordLower, "session"):
		coloredWord = app.replaceWordLower(inputWord, "session", "\033[36m")
	case strings.Contains(inputWordLower, "log"):
		words := []string{"logged", "login"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "regi"):
		words := []string{"registered", "registration"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "auth"):
		words := []string{"authenticating", "authentication", "authenticate", "authorization"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "return"):
		words := []string{"returned", "returne", "return"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "listen"):
		words := []string{"listening", "listener", "listen"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "open"):
		words := []string{"opening", "opened", "open"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "creat"):
		words := []string{"created", "creating", "creates", "create"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "boot"):
		words := []string{"reboot", "booting", "boot"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "load"):
		words := []string{"overloading", "overloaded", "overload", "uploading", "uploaded", "uploads", "upload", "downloading", "downloaded", "downloads", "download", "loading", "loaded", "load"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "up"):
		words := []string{"updates", "updated", "updating", "update", "upgrades", "upgraded", "upgrading", "upgrade", "setup"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "sync"):
		words := []string{"synchronization", "synchronize", "sync"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "launch"):
		words := []string{"launched", "launching", "launch"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "chang"):
		words := []string{"changed", "changing", "change"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "clea"):
		words := []string{"cleaning", "cleaner", "clearing", "cleared", "clear"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "skip"):
		words := []string{"skipping", "skipped", "skip"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "miss"):
		words := []string{"missing", "missed"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "mount"):
		words := []string{"mountpoint", "mounted", "mounting", "mount"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "conf"):
		words := []string{"configurations", "configuration", "configuring", "configured", "configure", "config"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "read"):
		words := []string{"reading", "readed", "read"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "writ"):
		words := []string{"writing", "writed", "write"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "sav"):
		words := []string{"saved", "saving", "save"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "paus"):
		words := []string{"paused", "pausing", "pause"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "norm"):
		words := []string{"normal", "norm"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "alert"):
		words := []string{"alerting", "alert"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "noti"):
		words := []string{"notifications", "notification", "notify", "noting", "notice"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "in"):
		words := []string{"informations", "information", "informing", "informed", "info", "installation", "installing", "install", "initialization", "initial"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "out"):
		words := []string{"timeout", "stdout"}
		for _, word := range words {
			if strings.Contains(inputWordLower, word) {
				coloredWord = app.replaceWordLower(inputWord, word, "\033[36m")
				break
			}
		}
	case strings.Contains(inputWordLower, "debug"):
		coloredWord = app.replaceWordLower(inputWord, "debug", "\033[36m")
	case strings.Contains(inputWordLower, "verbose"):
		coloredWord = app.replaceWordLower(inputWord, "verbose", "\033[36m")
	case strings.Contains(inputWordLower, "level"):
		coloredWord = app.replaceWordLower(inputWord, "level", "\033[36m")
	case strings.Contains(inputWordLower, "status"):
		coloredWord = app.replaceWordLower(inputWord, "status", "\033[36m")
	case strings.Contains(inputWordLower, "shutdown"):
		coloredWord = app.replaceWordLower(inputWord, "shutdown", "\033[36m")
	}
	return coloredWord
}

// ---------------------------------------- Log output ----------------------------------------

// Покраска видимого окна (#92)
// Красим только неокрашенные строки в диапазоне
func (app *App) ensureLogColored(start, end int) {
	if !app.lazyColor {
		return
	}
	if start < 0 {
		start = 0
	}
	if end > len(app.coloredLogLines) {
		end = len(app.coloredLogLines)
	}
	if start >= end {
		return
	}
	// Красим чанками параллельно, сохраняя детерминированный порядок вывода
	workers := min(commandLineWorkers(), end-start)
	chunkSize := (end - start + workers - 1) / workers
	var wg sync.WaitGroup
	wg.Add(workers)
	for worker := range workers {
		s := start + worker*chunkSize
		e := min(s+chunkSize, end)
		go func() {
			defer wg.Done()
			for i := s; i < e; i++ {
				if !app.logColored[i] {
					app.coloredLogLines[i] = app.lineColor(app.filteredLogLines[i])
					app.logColored[i] = true
				}
			}
		}()
	}
	wg.Wait()
}

// Функция для обновления вывода журнала (параметр для прокрутки в самый вниз)
func (app *App) updateLogsView(lowerDown bool) {
	app.logStateMutex.Lock()
	defer app.logStateMutex.Unlock()
	app.updateLogsViewLocked(lowerDown)
}

// Обновление вывода журнала при удерживаемой блокировке состояния вывода
func (app *App) updateLogsViewLocked(lowerDown bool) {
	// Получаем доступ к выводу журнала
	v, err := app.gui.View("logs")
	if err != nil {
		return
	}
	// Очищаем окно для отображения новых строк
	v.Clear()
	// Получаем ширину и высоту окна
	viewWidth, viewHeight := v.Size()
	// Фиксируем высоту окна для копирования видимой части текста
	app.logsViewHeight = viewHeight
	// Опускаем в самый низ, только если это не ручной скролл (отключается параметром)
	if lowerDown {
		// Если количество строк больше высоты окна, опускаем в самый низ
		if len(app.coloredLogLines) > viewHeight-1 {
			app.logScrollPos = len(app.coloredLogLines) - viewHeight - 1
		} else {
			app.logScrollPos = 0
		}
	}
	// Позиция скролла не может быть меньше 0
	if app.logScrollPos < 0 {
		app.logScrollPos = 0
	}
	// Определяем количество строк для отображения, начиная с позиции logScrollPos
	startLine := app.logScrollPos
	endLine := min(startLine+viewHeight, len(app.coloredLogLines))
	// Учитываем auto wrap (только в конце лога) и проверяем, что журнал не пустой
	if app.logScrollPos == len(app.coloredLogLines)-viewHeight-1 && len(app.coloredLogLines) > 0 {
		var viewLines = 0                            // количество строк для вывода
		var viewCounter = 0                          // обратный счетчик видимых строк для остановки
		var viewIndex = len(app.coloredLogLines) - 1 // начальный индекс для строк с конца
		for viewIndex >= 0 && viewIndex < len(app.coloredLogLines) {
			// #45 Проверка, что индекс не вышел за пределы массива (исправлено: проверка ДО использования индекса)

			// Фиксируем текущую входную строку и счетчик
			viewLines += 1
			viewCounter += 1
			// Получаем длинну видимых символов в строке с конца
			lengthLine := len([]rune(ansiEscape.ReplaceAllString(app.coloredLogLines[viewIndex], "")))
			// Если длинна строки больше ширины окна, получаем количество дополнительных строк
			if lengthLine > viewWidth && viewWidth > 0 {
				// Увеличивая счетчик и пропускаем строки
				viewCounter += lengthLine / viewWidth
			}
			// Если счетчик привысил количество видимых строк, вычетаем последнюю строку из видимости
			if viewCounter > viewHeight {
				viewLines -= 1
			}
			if viewCounter >= viewHeight {
				break
			}
			// Уменьшаем индекс
			viewIndex -= 1
		}
		// Индекс начала печати не должен быть меньше 0
		printStart := max(len(app.coloredLogLines)-viewLines-1, 0)
		// Красим видимый диапазон в конце лога перед выводом
		app.ensureLogColored(printStart, endLine)
		for i := printStart; i < endLine; i++ {
			_, _ = fmt.Fprintln(v, app.coloredLogLines[i])
		}
	} else {
		// Красим видимый диапазон перед выводом
		app.ensureLogColored(startLine, endLine)
		// Проходим по отфильтрованным строкам и выводим их
		for i := startLine; i < endLine; i++ {
			_, _ = fmt.Fprintln(v, app.coloredLogLines[i])
		}
	}
	// Вычисляем процент прокрутки и обновляем заголовок
	var percentage = 0
	if len(app.coloredLogLines) > 0 {
		// Стартовая позиция + размер текущего вывода логов и округляем в большую сторону (math)
		percentage = int(math.Ceil(float64((startLine+viewHeight)*100) / float64(len(app.coloredLogLines))))
		if percentage > 100 {
			app.logsTitle = fmt.Sprintf(
				"Logs: 100%% (%d) ["+app.debugLoadTime+"]",
				len(app.coloredLogLines),
			)
		} else {
			app.logsTitle = fmt.Sprintf("Logs: %d%% (%d/%d) ["+app.debugLoadTime+"]",
				percentage,
				startLine+1+viewHeight,
				len(app.coloredLogLines),
			)
		}
	} else {
		app.logsTitle = "Logs: 0% (0) [" + app.debugLoadTime + "]"
	}
	app.viewScrollLogs(percentage)
}

// Функция для обновления интерфейса скроллинга
func (app *App) viewScrollLogs(percentage int) {
	vScroll, _ := app.gui.View("scrollLogs")
	vScroll.Clear()
	// Определяем высоту окна
	_, viewHeight := vScroll.Size()
	// Заполняем скролл пробелами, если вывод пустой или не выходит за пределы окна
	if percentage == 0 || percentage > 100 {
		_, _ = fmt.Fprintln(vScroll, "▲")
		for i := 1; i < viewHeight-1; i++ {
			_, _ = fmt.Fprintln(vScroll, " ")
		}
		_, _ = fmt.Fprintln(vScroll, "▼")
	} else {
		// Рассчитываем позицию курсора (корректируем процент на размер скролла и верхней стрелки)
		scrollPosition := (viewHeight*percentage)/100 - 3 - 1
		_, _ = fmt.Fprintln(vScroll, "▲")
		// Выводим строки с пробелами и символом █
	for_scroll:
		for i := 1; i < viewHeight-3; i++ {
			// Проверяем текущую поизицию
			switch {
			case i == scrollPosition:
				// Выводим скролл
				_, _ = fmt.Fprintln(vScroll, "███")
			case scrollPosition <= 0 || app.logScrollPos == 0:
				// Если вышли за пределы окна или текст находится в самом начале, устанавливаем курсор в начало
				_, _ = fmt.Fprintln(vScroll, "███")
				// Остальное заполняем пробелами с учетом стрелки и курсора (-4) до последней стрелки (-1)
				for i := 4; i < viewHeight-1; i++ {
					_, _ = fmt.Fprintln(vScroll, " ")
				}
				break for_scroll
			default:
				// Пробелы на остальных строках
				_, _ = fmt.Fprintln(vScroll, " ")
			}
		}
		_, _ = fmt.Fprintln(vScroll, "▼")
	}
}

// Функция для скроллинга вниз
func (app *App) scrollDownLogs(step int) error {
	app.logStateMutex.Lock()
	defer app.logStateMutex.Unlock()
	v, err := app.gui.View("logs")
	if err != nil {
		return err
	}
	// Получаем высоту окна, что бы не опускать лог с пустыми строками
	_, viewHeight := v.Size()
	// Проверяем, что размер журнала больше размера окна
	if len(app.coloredLogLines) > viewHeight {
		// Увеличиваем позицию прокрутки
		app.logScrollPos += step
		// Если достигнут конец списка, останавливаем на максимальной длинне с учетом высоты окна
		if app.logScrollPos > len(app.coloredLogLines)-1-viewHeight {
			app.logScrollPos = len(app.coloredLogLines) - 1 - viewHeight
			// Включаем автоскролл (если он не отключен)
			if !app.disableAutoScroll {
				app.autoScroll = true
			} else {
				app.autoScroll = false
			}
			if !app.testMode {
				app.updateStatus()
			}
		}
		// Вызываем функцию для обновления отображения журнала
		app.updateLogsViewLocked(false)
	}
	return nil
}

// Функция для скроллинга вверх
func (app *App) scrollUpLogs(step int) error {
	app.logStateMutex.Lock()
	defer app.logStateMutex.Unlock()
	app.logScrollPos -= step
	if app.logScrollPos < 0 {
		app.logScrollPos = 0
	}
	// Отключаем автоскролл
	app.autoScroll = false
	if !app.testMode {
		app.updateStatus()
	}
	app.updateLogsViewLocked(false)
	return nil
}

// Функция для переход к началу журнала
func (app *App) pageUpLogs() {
	app.logStateMutex.Lock()
	defer app.logStateMutex.Unlock()
	app.logScrollPos = 0
	app.autoScroll = false
	if !app.testMode {
		app.updateStatus()
	}
	app.updateLogsViewLocked(false)
}

// Функция для очистки поля ввода фильтра вывода лога
func (app *App) clearFilterEditor(g *gocui.Gui) {
	v, _ := g.View("filter")
	// Очищаем содержимое View
	v.Clear()
	// Устанавливаем курсор на начальную позицию
	if err := v.SetCursor(0, 0); err != nil {
		return
	}
	// Очищаем буфер фильтра
	app.filterText = ""
	// Отменяем отложенный запуск фильтра, чтобы очистка применилась мгновенно
	if app.filterDebounceTimer != nil {
		app.filterDebounceTimer.Stop()
	}
	app.applyFilter(false)
}

// Функция для очистки поля ввода фильтра списков
func (app *App) clearFilterListEditor(g *gocui.Gui) {
	v, _ := g.View("filterList")
	v.Clear()
	if err := v.SetCursor(0, 0); err != nil {
		return
	}
	app.filterListText = ""
	app.applyFilterList()
}

// Принудительно перечитываем события Windows при ручном обновлении вывода
func (app *App) forceWinEventReload() {
	if app.getOS == "windows" && app.lastWindow == "services" {
		app.updateFile = true
	}
}

// Функция для обновления последнего выбранного вывода лога (параметр для загрузки журнала)
func (app *App) updateLogOutput(newUpdate bool) {
	// Выполняем обновление интерфейса через метод Update для иницилизации перерисовки интерфейса
	app.gui.Update(func(g *gocui.Gui) error {
		// Сбрасываем автоскролл, что бы опустить журнал вниз, т.к. это всегда ручное обновление
		if !app.disableAutoScroll {
			app.autoScroll = true
		} else {
			app.autoScroll = false
		}
		if !app.testMode {
			app.updateStatus()
		}
		// Фиксируем состояние в основном цикле, чтобы горутина не читала его во время изменения
		window := app.lastWindow
		selected := app.lastSelected
		switch window {
		case "services":
			app.loadLogAsync(func() {
				app.loadJournalLogs(selected, newUpdate)
			})
		case "varLogs":
			app.loadLogAsync(func() {
				app.loadFileLogs(selected, newUpdate)
			})
		case "docker":
			app.loadLogAsync(func() {
				app.loadDockerLogs(selected, newUpdate)
			})
		}
		return nil
	})
}

// Запускает фоновое обновление с изменяемым интервалом (параметры для обновления времени и загрузки журнала)
func (app *App) updateLogBackground(secondsChan chan int, newUpdate bool) {
	seconds := app.logUpdateSeconds
	// Проверяем, есть ли в канале новое значение интервала
	select {
	case s := <-secondsChan:
		seconds = s
	default:
	}
	// Таймер
	ticker := time.NewTicker(time.Duration(seconds) * time.Second)
	// Гарантируем остановку таймера при выходе из функции
	defer ticker.Stop()
	for {
		select {
		// Если в канал поступило новое значение, перезапускаем таймер с новым интервалом
		case newSeconds := <-secondsChan:
			ticker.Reset(time.Duration(newSeconds) * time.Second)
		// Когда срабатывает таймер, выполняем обновление логов
		case <-ticker.C:
			app.gui.Update(func(g *gocui.Gui) error {
				// Обновляем журнал только если включен автоскролл
				if !app.autoScroll {
					return nil
				}
				// Фиксируем состояние в основном цикле, чтобы горутина не читала его во время изменения
				window := app.lastWindow
				selected := app.lastSelected
				switch window {
				case "services":
					app.tryLoadLogAsync(func() {
						app.loadJournalLogs(selected, newUpdate)
					})
				case "varLogs":
					app.tryLoadLogAsync(func() {
						app.loadFileLogs(selected, newUpdate)
					})
				case "docker":
					app.tryLoadLogAsync(func() {
						app.loadDockerLogs(selected, newUpdate)
					})
				}
				return nil
			})
		}
	}
}

// Функция для обновления вывода при изменение размера окна
func (app *App) updateWindowSize(seconds int) {
	for {
		app.gui.Update(func(g *gocui.Gui) error {
			v, err := g.View("logs")
			if err != nil {
				log.Panicln(err)
			}
			windowWidth, windowHeight := v.Size()
			if windowWidth != app.windowWidth || windowHeight != app.windowHeight {
				app.windowWidth, app.windowHeight = windowWidth, windowHeight
				app.updateLogsView(true)
				if v, err := g.View("services"); err == nil {
					_, viewHeight := v.Size()
					app.maxVisibleServices = viewHeight
				}
				if v, err := g.View("varLogs"); err == nil {
					_, viewHeight := v.Size()
					app.maxVisibleFiles = viewHeight
				}
				if v, err := g.View("docker"); err == nil {
					_, viewHeight := v.Size()
					app.maxVisibleDockerContainers = viewHeight
				}
				app.applyFilterList()
				app.updateStatus()
			}
			// Обновляем ширину для фильтрации по дате
			maxX, _ := g.Size()
			leftPanelWidth := maxX / 4
			filterWidth := (maxX - leftPanelWidth - 1) / 2
			if _, err := g.View("sinceFilter"); err == nil {
				if _, err := g.SetView("sinceFilter", leftPanelWidth+1, 0, leftPanelWidth+1+filterWidth, 2, 0); err != nil {
					return nil
				}
			}
			if _, err := g.View("untilFilter"); err == nil {
				if _, err := g.SetView("untilFilter", leftPanelWidth+1+filterWidth+1, 0, maxX-1, 2, 0); err != nil {
					return nil
				}
			}
			return nil
		})
		time.Sleep(time.Duration(seconds) * time.Second)
	}
}

// Функция для фиксации места загрузки журнала с помощью делимитра (параметр для обновления места и времени загрузки)
func (app *App) updateDelimiter(newUpdate bool) {
	if newUpdate {
		// Фиксируем (сохраняем) предпоследнюю (-2, т.к. последняя строка всегда пустая) строку для вставки делимитра (если это ручной выбор из списка) или выходим
		if len(app.currentLogLines) > 2 {
			app.lastUpdateLine = app.currentLogLines[len(app.currentLogLines)-2]
		} else {
			return
		}
		// Сбрасываем автоскролл
		if !app.disableAutoScroll {
			app.autoScroll = true
		} else {
			app.autoScroll = false
		}
		if !app.testMode {
			app.updateStatus()
		}
		// Фиксируем новое время загрузки журнала
		app.updateTime = time.Now().Format("15:04:05")
	} else {
		// Ищем индекс строки в массиве с конца
		delimiterIndex := 0
		for i, v := range slices.Backward(app.currentLogLines) {
			if v == app.lastUpdateLine {
				delimiterIndex = i
				break
			}
		}
		// Проверяем, что строка найдена и найденный индекс меньше длинны массива строк
		if delimiterIndex > 0 && delimiterIndex < len(app.currentLogLines)-2 {
			// Формируем длинну делимитра
			v, _ := app.gui.View("logs")
			width, _ := v.Size()
			lengthDelimiter := width/2 - 5
			delimiter1 := strings.Repeat("⎯", lengthDelimiter)
			delimiter2 := delimiter1
			if width > lengthDelimiter+lengthDelimiter+10 {
				delimiter2 = strings.Repeat("⎯", lengthDelimiter+1)
			}
			var delimiterString = delimiter1 + " " + app.updateTime + " " + delimiter2
			// Вставляем новую строку после указанного индекса + 1 пустая строка (сдвигая остальные строки массива)
			app.currentLogLines = append(app.currentLogLines[:delimiterIndex+1],
				append([]string{delimiterString}, app.currentLogLines[delimiterIndex+1:]...)...)
		}
	}
}

// ---------------------------------------- Key Binding ----------------------------------------

// Карта для сопостовления сочетаний клавиш со значениями из конфигурации (#23)
var keyMap = map[string]gocui.Key{
	"f1":        gocui.KeyF1,
	"f2":        gocui.KeyF2,
	"f3":        gocui.KeyF3,
	"f4":        gocui.KeyF4,
	"f5":        gocui.KeyF5,
	"f6":        gocui.KeyF6,
	"f7":        gocui.KeyF7,
	"f8":        gocui.KeyF8,
	"f9":        gocui.KeyF9,
	"f10":       gocui.KeyF10,
	"f11":       gocui.KeyF11,
	"f12":       gocui.KeyF12,
	"ctrl+a":    gocui.KeyCtrlA,
	"ctrl+b":    gocui.KeyCtrlB,
	"ctrl+c":    gocui.KeyCtrlC,
	"ctrl+d":    gocui.KeyCtrlD,
	"ctrl+e":    gocui.KeyCtrlE,
	"ctrl+f":    gocui.KeyCtrlF,
	"ctrl+g":    gocui.KeyCtrlG,
	"ctrl+h":    gocui.KeyCtrlH,
	"ctrl+i":    gocui.KeyCtrlI,
	"ctrl+j":    gocui.KeyCtrlJ,
	"ctrl+k":    gocui.KeyCtrlK,
	"ctrl+l":    gocui.KeyCtrlL,
	"ctrl+m":    gocui.KeyCtrlM,
	"ctrl+n":    gocui.KeyCtrlN,
	"ctrl+o":    gocui.KeyCtrlO,
	"ctrl+p":    gocui.KeyCtrlP,
	"ctrl+q":    gocui.KeyCtrlQ,
	"ctrl+r":    gocui.KeyCtrlR,
	"ctrl+s":    gocui.KeyCtrlS,
	"ctrl+t":    gocui.KeyCtrlT,
	"ctrl+u":    gocui.KeyCtrlU,
	"ctrl+v":    gocui.KeyCtrlV,
	"ctrl+w":    gocui.KeyCtrlW,
	"ctrl+x":    gocui.KeyCtrlX,
	"ctrl+y":    gocui.KeyCtrlY,
	"ctrl+z":    gocui.KeyCtrlZ,
	"tab":       gocui.KeyTab,
	"shift+tab": gocui.KeyBacktab,
	"enter":     gocui.KeyEnter,
	"space":     gocui.KeySpace,
	"backspace": gocui.KeyBackspace,
	"del":       gocui.KeyDelete,
	"delete":    gocui.KeyDelete,
	"esc":       gocui.KeyEsc,
	"escape":    gocui.KeyEsc,
}

// Функция для опредиления клавиш из конфигурации (#23)
func getHotkey(configKey, defaultKey string) (any, gocui.Modifier) {
	// Опускаем регистр для всех вхождений (букв и сочетаний)
	inputKey := strings.ToLower(configKey)
	switch {
	// Если это одна буква, конвертируем string в rune и извлекаем значение
	case len(inputKey) == 1:
		if r, _ := utf8.DecodeRuneInString(inputKey); r != utf8.RuneError {
			return r, gocui.ModNone
		}
	// Возвращяем alt mode
	case strings.HasPrefix(inputKey, "alt+"):
		keyAlt := strings.Replace(inputKey, "alt+", "", 1)
		key, exists := keyMap[keyAlt]
		if exists {
			return key, gocui.ModAlt
		}
	// Если сочетание клавиш содержит shift, извлекаем последнюю букву в верхнем регистре
	case strings.HasPrefix(inputKey, "shift+") && inputKey != "shift+tab":
		inputKey = strings.ToTitle(configKey)
		return []rune(inputKey)[len(inputKey)-1], gocui.ModNone
	default:
		// Ищем сочетание клавиш в карте
		key, exists := keyMap[inputKey]
		if exists {
			return key, gocui.ModNone
		}
	}
	// Возвращяем значение по умолчанию (которое передается во втором параметре)
	if len(defaultKey) == 1 {
		if r, _ := utf8.DecodeRuneInString(defaultKey); r != utf8.RuneError {
			return r, gocui.ModNone
		}
	}
	return keyMap[defaultKey], gocui.ModNone
}

// Функция для биндинга клавиш
func (app *App) setupKeybindings() error {
	mainViews := []string{
		"filterList",
		"services",
		"varLogs",
		"docker",
		"filter",
		"sinceFilter",
		"untilFilter",
		"logs",
	}

	// Открытие окна справки (F1)
	customHelp, altMode := getHotkey(config.Hotkeys.ShowHelp, "f1")
	helpHandler := func(g *gocui.Gui, v *gocui.View) error {
		app.showInterfaceHelp(g)
		// Удаляем глобальные биндинги
		g.DeleteKeybindings("")
		// Удаляем все биндинги назначенные для окон
		for _, viewName := range mainViews {
			g.DeleteKeybindings(viewName)
		}
		// Создаем временный биндинг на Esc для закрытия окна
		if err := app.gui.SetKeybinding("", gocui.KeyEsc, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
			app.closeHelp(g)
			// Возвращяем стандартные биндиги после закрытия окна справки
			if err := app.setupKeybindings(); err != nil {
				log.Panicln("Error key bindings", err)
			}
			return nil
		}); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("", gocui.KeyCtrlC, gocui.ModNone, quit); err != nil {
			return err
		}
		return nil
	}
	if err := app.gui.SetKeybinding("", customHelp, altMode, helpHandler); err != nil {
		return err
	}

	// Открытие окна для переключения ssh хостов и контекстов (F2)
	customManager, altMode := getHotkey(config.Hotkeys.ShowManager, "f2")
	managerHandler := func(g *gocui.Gui, v *gocui.View) error {
		app.showInterfaceManager(g)
		g.DeleteKeybindings("")
		if v, err := g.SetCurrentView("sshManager"); err == nil {
			v.FrameColor = app.selectedFrameColor
			v.TitleColor = app.selectedTitleColor
		}
		for _, viewName := range mainViews {
			g.DeleteKeybindings(viewName)
		}
		// Tab для переключения между окнами
		customTab, altMode := getHotkey(config.Hotkeys.SwitchWindow, "tab")
		views := []string{
			"sshManager",
			"dockerContextManager",
			"kubernetesContextManager",
			"kubernetesNamespaceManager",
		}
		_ = app.gui.SetKeybinding("", customTab, altMode, func(g *gocui.Gui, v *gocui.View) error {
			return app.nextViewManager(g, v, views)
		})
		customBackTab, altMode := getHotkey(config.Hotkeys.BackSwitchWindows, "shift+tab")
		backViews := []string{
			"kubernetesNamespaceManager",
			"kubernetesContextManager",
			"dockerContextManager",
			"sshManager",
		}
		_ = app.gui.SetKeybinding("", customBackTab, altMode, func(g *gocui.Gui, v *gocui.View) error {
			return app.nextViewManager(g, v, backViews)
		})
		customEnter, altModeEnter := getHotkey(config.Hotkeys.LoadJournal, "enter")
		// Управление в окне sshManager
		if err := g.SetKeybinding("sshManager", gocui.KeyArrowUp, gocui.ModNone, app.moveCursorUp); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("sshManager", gocui.KeyArrowDown, gocui.ModNone, app.moveCursorDown); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("sshManager", customEnter, altModeEnter, app.getSelectedLine); err != nil {
			log.Panicln(err)
		}
		// Управление в окне dockerContextManager
		if err := g.SetKeybinding("dockerContextManager", gocui.KeyArrowUp, gocui.ModNone, app.moveCursorUp); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("dockerContextManager", gocui.KeyArrowDown, gocui.ModNone, app.moveCursorDown); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("dockerContextManager", customEnter, altModeEnter, app.getSelectedLine); err != nil {
			log.Panicln(err)
		}
		// Управление в окне kubernetesContextManager
		if err := g.SetKeybinding("kubernetesContextManager", gocui.KeyArrowUp, gocui.ModNone, app.moveCursorUp); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("kubernetesContextManager", gocui.KeyArrowDown, gocui.ModNone, app.moveCursorDown); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("kubernetesContextManager", customEnter, altModeEnter, app.getSelectedLine); err != nil {
			log.Panicln(err)
		}
		// Управление в окне kubernetesNamespaceManager
		if err := g.SetKeybinding("kubernetesNamespaceManager", gocui.KeyArrowUp, gocui.ModNone, app.moveCursorUp); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("kubernetesNamespaceManager", gocui.KeyArrowDown, gocui.ModNone, app.moveCursorDown); err != nil {
			log.Panicln(err)
		}
		if err := g.SetKeybinding("kubernetesNamespaceManager", customEnter, altModeEnter, app.getSelectedLine); err != nil {
			log.Panicln(err)
		}
		// Закрытие окна
		if err := app.gui.SetKeybinding("", gocui.KeyEsc, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
			app.closeManager(g)
			if err := app.setupKeybindings(); err != nil {
				log.Panicln("Error key bindings", err)
			}
			app.restoreMainFocus(g)
			return nil
		}); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("", gocui.KeyCtrlC, gocui.ModNone, quit); err != nil {
			return err
		}
		return nil
	}
	if err := app.gui.SetKeybinding("", customManager, altMode, managerHandler); err != nil {
		return err
	}

	// ↑↑↑
	// Пролистывание вверх
	// Up (1)
	if err := app.gui.SetKeybinding("services", gocui.KeyArrowUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// PgUp (1) #10
	if err := app.gui.SetKeybinding("services", gocui.KeyPgup, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyPgup, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyPgup, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// Custom up from config
	// Default: k (1)
	customUp, altMode := getHotkey(config.Hotkeys.Up, "k")
	if err := app.gui.SetKeybinding("services", customUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// Shift+Up (10)
	if err := app.gui.SetKeybinding("services", gocui.KeyArrowUp, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowUp, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowUp, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 10)
	}); err != nil {
		return err
	}
	// Shift+PgUp (10)
	if err := app.gui.SetKeybinding("services", gocui.KeyPgup, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyPgup, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyPgup, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 10)
	}); err != nil {
		return err
	}
	// Custom up from config
	// Default: shift+k (10)
	customQuickUp, altMode := getHotkey(config.Hotkeys.QuickUp, "K")
	if err := app.gui.SetKeybinding("services", customQuickUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customQuickUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customQuickUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 10)
	}); err != nil {
		return err
	}
	// Alt+Up (100)
	if err := app.gui.SetKeybinding("services", gocui.KeyArrowUp, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowUp, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowUp, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 100)
	}); err != nil {
		return err
	}
	// Alt+PgUp (100)
	if err := app.gui.SetKeybinding("services", gocui.KeyPgup, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyPgup, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyPgup, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 100)
	}); err != nil {
		return err
	}
	// Custom up from config
	// Default: ctrl+k (100)
	customVeryQuickUp, altMode := getHotkey(config.Hotkeys.VeryQuickUp, "ctrl+k")
	if err := app.gui.SetKeybinding("services", customVeryQuickUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customVeryQuickUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customVeryQuickUp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 100)
	}); err != nil {
		return err
	}

	// ↓↓↓
	// Перемещение вниз к следующей службе (функция nextService), файлу (nextFileName) или контейнеру (nextDockerContainer)
	// Down (1)
	if err := app.gui.SetKeybinding("services", gocui.KeyArrowDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// PgDown (1) #10
	if err := app.gui.SetKeybinding("services", gocui.KeyPgdn, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyPgdn, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyPgdn, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// Custom down from config
	// Default: j (1)
	customDown, altMode := getHotkey(config.Hotkeys.Down, "j")
	if err := app.gui.SetKeybinding("services", customDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// Быстрое пролистывание вниз через 10 записей
	// Shift+Down (10)
	if err := app.gui.SetKeybinding("services", gocui.KeyArrowDown, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowDown, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowDown, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 10)
	}); err != nil {
		return err
	}
	// Shift+PgDown (10)
	if err := app.gui.SetKeybinding("services", gocui.KeyPgdn, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyPgdn, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyPgdn, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 10)
	}); err != nil {
		return err
	}
	// Custom down from config
	// Default: shift+j (10)
	customQuickDown, altMode := getHotkey(config.Hotkeys.QuickDown, "J")
	if err := app.gui.SetKeybinding("services", customQuickDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customQuickDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customQuickDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 10)
	}); err != nil {
		return err
	}
	// Alt+Down (100)
	if err := app.gui.SetKeybinding("services", gocui.KeyArrowDown, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowDown, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowDown, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 100)
	}); err != nil {
		return err
	}
	// Alt+PgDown (100)
	if err := app.gui.SetKeybinding("services", gocui.KeyPgdn, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.KeyPgdn, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyPgdn, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 100)
	}); err != nil {
		return err
	}
	// Custom down from config
	// Default: ctrl+j (100)
	customVeryQuickDown, altMode := getHotkey(config.Hotkeys.VeryQuickDown, "ctrl+j")
	if err := app.gui.SetKeybinding("services", customVeryQuickDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customVeryQuickDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customVeryQuickDown, altMode, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 100)
	}); err != nil {
		return err
	}

	// Filtering mode (↑/↓)
	// Переключение между режимами фильтрации через Up/Down для выбранного окна
	if err := app.gui.SetKeybinding("filter", gocui.KeyArrowUp, gocui.ModNone, app.setFilterModeUp); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("filter", gocui.KeyArrowDown, gocui.ModNone, app.setFilterModeDown); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", gocui.KeyArrowUp, gocui.ModNone, app.setFilterModeUp); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", gocui.KeyArrowDown, gocui.ModNone, app.setFilterModeDown); err != nil {
		return err
	}
	// PgUp/PgDown
	if err := app.gui.SetKeybinding("filter", gocui.KeyPgup, gocui.ModNone, app.setFilterModeUp); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("filter", gocui.KeyPgdn, gocui.ModNone, app.setFilterModeDown); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", gocui.KeyPgup, gocui.ModNone, app.setFilterModeUp); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", gocui.KeyPgdn, gocui.ModNone, app.setFilterModeDown); err != nil {
		return err
	}
	// Custom up and down for switch filter mode from config (ctrl+k b ctrl+j)
	customUpFilterMode, altModeUp := getHotkey(config.Hotkeys.SwitchFilterMode, "ctrl+k")
	customDownFilterMode, altModeDown := getHotkey(config.Hotkeys.BackSwitchFilterMode, "ctrl+j")
	if err := app.gui.SetKeybinding("filter", customUpFilterMode, altModeUp, app.setFilterModeUp); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("filter", customDownFilterMode, altModeDown, app.setFilterModeDown); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", customUpFilterMode, altModeUp, app.setFilterModeUp); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", customDownFilterMode, altModeDown, app.setFilterModeDown); err != nil {
		return err
	}

	// ←/→
	// Custom left and right from config
	customLeft, altModeLeft := getHotkey(config.Hotkeys.Left, "h")
	customRight, altModeRight := getHotkey(config.Hotkeys.Right, "l")
	// Переключение выбора журналов для systemd/journald (отключено для Windows)
	if app.getOS != "windows" {
		// Left/Right
		if err := app.gui.SetKeybinding("services", gocui.KeyArrowLeft, gocui.ModNone, app.setUnitListLeft); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("services", gocui.KeyArrowRight, gocui.ModNone, app.setUnitListRight); err != nil {
			return err
		}
		// Custom by default: h/l (100)
		if err := app.gui.SetKeybinding("services", customLeft, altModeLeft, app.setUnitListLeft); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("services", customRight, altModeRight, app.setUnitListRight); err != nil {
			return err
		}
	}
	// Переключение выбора журналов для File System
	if app.keybindingsEnabled {
		// Установка привязок
		if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowLeft, gocui.ModNone, app.setLogFilesListLeft); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("varLogs", gocui.KeyArrowRight, gocui.ModNone, app.setLogFilesListRight); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("varLogs", customLeft, altModeLeft, app.setLogFilesListLeft); err != nil {
			return err
		}
		if err := app.gui.SetKeybinding("varLogs", customRight, altModeRight, app.setLogFilesListRight); err != nil {
			return err
		}
	} else {
		// Удаление привязок
		if err := app.gui.DeleteKeybinding("varLogs", gocui.KeyArrowLeft, gocui.ModNone); err != nil {
			return err
		}
		if err := app.gui.DeleteKeybinding("varLogs", gocui.KeyArrowRight, gocui.ModNone); err != nil {
			return err
		}
		if err := app.gui.DeleteKeybinding("varLogs", customLeft, altModeLeft); err != nil {
			return err
		}
		if err := app.gui.DeleteKeybinding("varLogs", customRight, altModeRight); err != nil {
			return err
		}
	}
	// Переключение выбора журналов для Containerization System
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowLeft, gocui.ModNone, app.setContainersListLeft); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.KeyArrowRight, gocui.ModNone, app.setContainersListRight); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customLeft, altModeLeft, app.setContainersListLeft); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customRight, altModeRight, app.setContainersListRight); err != nil {
		return err
	}

	// Logs ↓↓↓
	// Пролистывание вывода журнала через 1/10/500 записей вниз
	// Down/PgDown/j (1)
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgdn, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(1)
	}); err != nil {
		return err
	}
	// Shift + Down/PgDown/j (10)
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowDown, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgdn, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customQuickDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(10)
	}); err != nil {
		return err
	}
	// Alt/Ctrl + Down/PgDown and Ctrl+j (500)
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowDown, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgdn, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowDown, gocui.ModMouseCtrl, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgdn, gocui.ModMouseCtrl, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customVeryQuickDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(500)
	}); err != nil {
		return err
	}

	// Logs ↑↑↑
	// Пролистывание вывода журнала через 1/10/500 записей вверх
	// Up/PgUp/k (1)
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgup, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(1)
	}); err != nil {
		return err
	}
	// Shift + Up/PgUp/k (10)
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowUp, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgup, gocui.ModShift, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(10)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customQuickUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(10)
	}); err != nil {
		return err
	}
	// Alt/Ctrl + Up/PgUp and Ctrl+k (500)
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowUp, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgup, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyArrowUp, gocui.ModMouseCtrl, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.KeyPgup, gocui.ModMouseCtrl, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(500)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customVeryQuickUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(500)
	}); err != nil {
		return err
	}

	// Tab для переключения между окнами
	customTab, altMode := getHotkey(config.Hotkeys.SwitchWindow, "tab")
	if err := app.gui.SetKeybinding("", customTab, altMode, app.nextView); err != nil {
		return err
	}
	// Shift+Tab (Back Tab) для переключения между окнами в обратном порядке
	customBackTab, altMode := getHotkey(config.Hotkeys.BackSwitchWindows, "shift+tab")
	if err := app.gui.SetKeybinding("", customBackTab, altMode, app.backView); err != nil {
		return err
	}

	// Enter для выбора службы и загрузки журналов
	customEnter, altModeEnter := getHotkey(config.Hotkeys.LoadJournal, "enter")
	if err := app.gui.SetKeybinding("services", customEnter, altModeEnter, app.selectService); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customEnter, altModeEnter, app.selectFile); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customEnter, altModeEnter, app.selectDocker); err != nil {
		return err
	}
	// Enter для загрузки журнала из фильтра по дате
	if err := app.gui.SetKeybinding("sinceFilter", customEnter, altModeEnter, func(g *gocui.Gui, v *gocui.View) error {
		app.forceWinEventReload()
		app.updateLogOutput(true)
		return nil
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("untilFilter", customEnter, altModeEnter, func(g *gocui.Gui, v *gocui.View) error {
		app.updateLogOutput(true)
		return nil
	}); err != nil {
		return err
	}

	// filter (/) slash
	// Переключение фокуса на окно фильтрации списков журналов
	customSlash, altMode := getHotkey(config.Hotkeys.GoToFilter, "/")
	if err := app.gui.SetKeybinding("services", customSlash, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.lastCurrentView = "services"
		app.backCurrentView = true
		return app.setSelectView(app.gui, "filterList")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customSlash, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.lastCurrentView = "varLogs"
		app.backCurrentView = true
		return app.setSelectView(app.gui, "filterList")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customSlash, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.lastCurrentView = "docker"
		app.backCurrentView = true
		return app.setSelectView(app.gui, "filterList")
	}); err != nil {
		return err
	}
	// В окне вывода журнала переключаемся на фильтр журнала
	if err := app.gui.SetKeybinding("logs", customSlash, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.lastCurrentView = "logs"
		app.backCurrentView = true
		return app.setSelectView(app.gui, "filter")
	}); err != nil {
		return err
	}
	// Enter for return to the window
	// Возврат к последнему окну до использования слэша с использование Enter из окна фильтрации
	if err := app.gui.SetKeybinding("filterList", customEnter, altModeEnter, func(g *gocui.Gui, v *gocui.View) error {
		if app.backCurrentView {
			app.backCurrentView = false
			return app.setSelectView(app.gui, app.lastCurrentView)
		} else {
			return nil
		}
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("filter", customEnter, altModeEnter, func(g *gocui.Gui, v *gocui.View) error {
		if app.backCurrentView {
			app.backCurrentView = false
			return app.setSelectView(app.gui, app.lastCurrentView)
		} else {
			return nil
		}
	}); err != nil {
		return err
	}

	// End/Ctrl+E
	// Перемещение к концу журнала
	if err := app.gui.SetKeybinding("", gocui.KeyEnd, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		// Сбрасываем автоскролл
		if !app.disableAutoScroll {
			app.autoScroll = true
		} else {
			app.autoScroll = false
		}
		app.updateStatus()
		app.updateLogsView(true)
		return nil
	}); err != nil {
		return err
	}
	customEnd, altMode := getHotkey(config.Hotkeys.GoToEnd, "ctrl+e")
	if err := app.gui.SetKeybinding("", customEnd, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if !app.disableAutoScroll {
			app.autoScroll = true
		} else {
			app.autoScroll = false
		}
		app.updateStatus()
		app.updateLogsView(true)
		return nil
	}); err != nil {
		return err
	}

	// Home/Ctrl+A
	// Перемещение к началу журнала
	if err := app.gui.SetKeybinding("", gocui.KeyHome, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		app.pageUpLogs()
		return nil
	}); err != nil {
		return err
	}
	customHome, altMode := getHotkey(config.Hotkeys.GoToTop, "ctrl+a")
	if err := app.gui.SetKeybinding("", customHome, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.pageUpLogs()
		return nil
	}); err != nil {
		return err
	}

	// tail mode "[" and "]"
	// Переключение для количества строк вывода
	customTailMore, altMode := getHotkey(config.Hotkeys.TailModeMore, "]")
	if err := app.gui.SetKeybinding("", customTailMore, altMode, app.setCountLogViewUp); err != nil {
		return err
	}
	customTailLess, altMode := getHotkey(config.Hotkeys.TailModeLess, "[")
	if err := app.gui.SetKeybinding("", customTailLess, altMode, app.setCountLogViewDown); err != nil {
		return err
	}

	// Update interval "{" and "}"
	// Увеличение фоновго интервала обновления журнала
	customUpdateIntervalMore, altMode := getHotkey(config.Hotkeys.UpdateIntervalMore, "}")
	if err := app.gui.SetKeybinding("", customUpdateIntervalMore, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.logUpdateSeconds >= 2 && app.logUpdateSeconds <= 9 {
			app.logUpdateSeconds++
			app.updateStatus()
		}
		return nil
	}); err != nil {
		return err
	}
	customUpdateIntervalLess, altMode := getHotkey(config.Hotkeys.UpdateIntervalLess, "{")
	if err := app.gui.SetKeybinding("", customUpdateIntervalLess, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.logUpdateSeconds >= 3 && app.logUpdateSeconds <= 10 {
			app.logUpdateSeconds--
			// Изменяем интервал в горутине
			app.secondsChan <- app.logUpdateSeconds
			app.updateStatus()
		}
		return nil
	}); err != nil {
		return err
	}

	// Auto update (Ctrl+U)
	// Включение или отключение автоматического скроллинга
	customAutoUpdate, altMode := getHotkey(config.Hotkeys.AutoUpdateJournal, "ctrl+u")
	if err := app.gui.SetKeybinding("", customAutoUpdate, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.disableAutoScroll {
			app.disableAutoScroll = false
			app.autoScroll = false
		} else {
			app.disableAutoScroll = true
			app.autoScroll = false
		}
		app.updateStatus()
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Update journal (Ctrl+R)
	// Ручное обновление текущего вывода журнала
	// Актуально в режиме выключенного автоматического обновления
	customUpdateJournal, altMode := getHotkey(config.Hotkeys.UpdateJournal, "ctrl+r")
	if err := app.gui.SetKeybinding("", customUpdateJournal, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.forceWinEventReload()
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Update lists (Ctrl+Q)
	// Обновить все текущие списки журналов вручную
	customUpdateLists, altMode := getHotkey(config.Hotkeys.UpdateLists, "ctrl+q")
	if err := app.gui.SetKeybinding("", customUpdateLists, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.getOS != "windows" {
			app.loadServices(app.selectUnits)
			app.loadFiles(app.selectPath)
		} else {
			app.loadWinFiles(app.selectPath)
		}
		app.loadDockerContainer(app.selectContainerizationSystem)
		return nil
	}); err != nil {
		return err
	}

	// Включение и отключение игнорирования регистра при фильтрации (Ctrl+I)
	customIgnoreCase, altMode := getHotkey(config.Hotkeys.SwitchIgnoreCaseFilter, "ctrl+i")
	if err := app.gui.SetKeybinding("", customIgnoreCase, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.ignoreCaseFilter = !app.ignoreCaseFilter
		app.logStateMutex.Lock()
		hasLogLines := len(app.currentLogLines) != 0
		app.logStateMutex.Unlock()
		if hasLogLines {
			app.updateLogsView(true)
			app.applyFilter(false)
			app.updateLogOutput(false)
		}
		app.updateStatus()
		return nil
	}); err != nil {
		return err
	}

	// Включение и отключение покраски логов (Ctrl+W)
	customColor, altMode := getHotkey(config.Hotkeys.SwitchColorMode, "ctrl+w")
	if err := app.gui.SetKeybinding("", customColor, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.colorModeDisable = !app.colorModeDisable
		app.logStateMutex.Lock()
		hasLogLines := len(app.currentLogLines) != 0
		app.logStateMutex.Unlock()
		if hasLogLines {
			app.updateLogsView(true)
			app.applyFilter(false)
			app.updateLogOutput(false)
		}
		app.updateStatus()
		return nil
	}); err != nil {
		return err
	}

	// Switch priority for journald and Windows Events (Ctrl+P)
	customPriority, altMode := getHotkey(config.Hotkeys.SwitchPriority, "ctrl+p")
	if err := app.gui.SetKeybinding("", customPriority, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.journalPriority = app.nextJournalPriority()
		// На Windows принудительно перечитываем события с новым фильтром
		app.forceWinEventReload()
		app.logStateMutex.Lock()
		hasLogLines := len(app.currentLogLines) != 0
		app.logStateMutex.Unlock()
		if hasLogLines {
			app.updateLogsView(true)
			app.applyFilter(false)
		}
		app.updateLogOutput(false)
		app.updateStatus()
		return nil
	}); err != nil {
		return err
	}

	// Switch system boot period hotkey for journald (Ctrl+B) #97
	customBoot, altMode := getHotkey(config.Hotkeys.SwitchSystemBootPeriod, "ctrl+b")
	if err := app.gui.SetKeybinding("", customBoot, altMode, func(g *gocui.Gui, v *gocui.View) error {
		app.journalBootPeriod = nextJournalBoot(app.journalBootPeriod, app.journalBootInitial, app.journalBootInitialSet)
		app.setStatusBootFilter()
		app.updateStatus()
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Docker log load mode from stream or file system (Ctrl+D)
	// Переключение режима чтения журналов Docker из потоков или файловой системы
	customDockerMode, altMode := getHotkey(config.Hotkeys.SwitchDockerMode, "ctrl+d")
	if err := app.gui.SetKeybinding("", customDockerMode, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.dockerStreamLogs {
			app.dockerStreamLogs = false
			app.dockerStreamLogsStatus = "json"
		} else {
			app.dockerStreamLogs = true
			app.dockerStreamLogsStatus = app.dockerStreamMode
		}
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Docker stream mode (Ctrl+S)
	// Переключение режима вывода потоков журналов (фильтрация по потоку)
	customStreamMode, altMode := getHotkey(config.Hotkeys.SwitchStreamMode, "ctrl+s")
	if err := app.gui.SetKeybinding("", customStreamMode, altMode, func(g *gocui.Gui, v *gocui.View) error {
		switch app.dockerStreamMode {
		case "stream":
			app.dockerStreamMode = "stdout"
		case "stdout":
			app.dockerStreamMode = "stderr"
		case "stderr":
			app.dockerStreamMode = "stream"
		}
		app.dockerStreamLogsStatus = app.dockerStreamMode
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Kubernetes pods mode (Ctrl+O)
	// Переключение режима чтения логов подов между current и previous (#98)
	customPreviousPods, altMode := getHotkey(config.Hotkeys.SwitchKubePreviousPods, "ctrl+o")
	if err := app.gui.SetKeybinding("", customPreviousPods, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.kubernetesPreviousPods == "previous" {
			app.kubernetesPreviousPods = "current"
		} else {
			app.kubernetesPreviousPods = "previous"
		}
		app.updateStatus()
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Docker timestamp (Ctrl+T)
	// Переключение режима вывода timestamp и названия потока
	customTimestamp, altMode := getHotkey(config.Hotkeys.TimestampShow, "ctrl+t")
	if err := app.gui.SetKeybinding("", customTimestamp, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.timestampDocker {
			app.timestampDocker = false
		} else {
			app.timestampDocker = true
		}
		app.updateLogOutput(false)
		return nil
	}); err != nil {
		return err
	}

	// Copy current view from log window to clipboard (Shfit+C)
	customCopy, altMode := getHotkey(config.Hotkeys.CopyToClipboard, "C")
	if err := app.gui.SetKeybinding("", customCopy, altMode, app.copyToClipboard); err != nil {
		return err
	}

	// Exit (Ctrl+C)
	// Очистка поля ввода для фильтрации списков или выход
	customExit, altMode := getHotkey(config.Hotkeys.Exit, "ctrl+c")
	if err := app.gui.SetKeybinding("filterList", customExit, altMode, func(g *gocui.Gui, v *gocui.View) error {
		if app.filterListText == "" {
			return quit(g, v)
		} else {
			// Очищаем фильтр
			app.clearFilterListEditor(g)
			// Возвращяемся к последнему окну из фильтра
			if app.backCurrentView {
				app.backCurrentView = false
				return app.setSelectView(app.gui, app.lastCurrentView)
			} else {
				return nil
			}
		}
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("services", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if app.filterListText == "" {
			return quit(g, v)
		} else {
			app.clearFilterListEditor(g)
			return nil
		}
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if app.filterListText == "" {
			return quit(g, v)
		} else {
			app.clearFilterListEditor(g)
			return nil
		}
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if app.filterListText == "" {
			return quit(g, v)
		} else {
			app.clearFilterListEditor(g)
			return nil
		}
	}); err != nil {
		return err
	}
	// Очистка поля ввода для фильтрации логов или выход
	if err := app.gui.SetKeybinding("filter", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if app.filterText == "" {
			return quit(g, v)
		} else {
			app.clearFilterEditor(g)
			if app.backCurrentView {
				app.backCurrentView = false
				return app.setSelectView(app.gui, app.lastCurrentView)
			} else {
				return nil
			}
		}
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if app.filterText == "" {
			return quit(g, v)
		} else {
			app.clearFilterEditor(g)
			return nil
		}
	}); err != nil {
		return err
	}
	// Очистка поля ввода для фильтрации по дате
	if err := app.gui.SetKeybinding("sinceFilter", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if v.FrameColor == app.errorColor {
			return quit(g, v)
		} else {
			app.sinceDateFilterMode = false
			v.FrameColor = app.errorColor
			v.Clear()
			_, _ = fmt.Fprint(v, app.sinceFilterText)
			app.updateStatusFilterByDate()
			return nil
		}
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("untilFilter", customExit, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		if v.FrameColor == app.errorColor {
			return quit(g, v)
		} else {
			app.untilDateFilterMode = false
			v.FrameColor = app.errorColor
			v.Clear()
			_, _ = fmt.Fprint(v, app.untilFilterText)
			app.updateStatusFilterByDate()
			return nil
		}
	}); err != nil {
		return err
	}

	// Mouse control
	// Привязка клика мыши для выбора элемента в списке журналов и изменения фокуса на окно
	if err := app.gui.SetKeybinding("filterList", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.setSelectView(g, "filterList")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("services", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		err := app.selectService(g, v)
		if err != nil {
			return err
		}
		return app.setSelectView(g, "services")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		err := app.selectFile(g, v)
		if err != nil {
			return err
		}
		return app.setSelectView(g, "varLogs")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		err := app.selectDocker(g, v)
		if err != nil {
			return err
		}
		return app.setSelectView(g, "docker")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("filter", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.setSelectView(g, "filter")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("sinceFilter", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.setSelectView(g, "sinceFilter")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("untilFilter", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.setSelectView(g, "untilFilter")
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.MouseLeft, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.setSelectView(g, "logs")
	}); err != nil {
		return err
	}

	// Скроллинг колесом мыши вверх/вниз на 1 элемент
	if err := app.gui.SetKeybinding("services", gocui.MouseWheelUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("services", gocui.MouseWheelDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextService(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.MouseWheelUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("varLogs", gocui.MouseWheelDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextFileName(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.MouseWheelUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.prevDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("docker", gocui.MouseWheelDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.nextDockerContainer(v, 1)
	}); err != nil {
		return err
	}
	// Скроллинг по журналу через 1 или 100 (alt/ctrl) строк
	if err := app.gui.SetKeybinding("logs", gocui.MouseWheelUp, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.MouseWheelUp, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.MouseWheelUp, gocui.ModMouseCtrl, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollUpLogs(100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.MouseWheelDown, gocui.ModNone, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(1)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.MouseWheelDown, gocui.ModAlt, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(100)
	}); err != nil {
		return err
	}
	if err := app.gui.SetKeybinding("logs", gocui.MouseWheelDown, gocui.ModMouseCtrl, func(g *gocui.Gui, v *gocui.View) error {
		return app.scrollDownLogs(100)
	}); err != nil {
		return err
	}

	return nil
}

// ---------------------------------------- Help ----------------------------------------

// Красит сочетание клавиш целиком зеленым цветом
func hotkeyColor(value string) string {
	return "\033[32m" + value + "\033[0m"
}

// Возвращает значение хоткея из конфигурации с фолбэком на значение по умолчанию
func hotkeyValue(configKey, defaultKey string) string {
	key := strings.TrimSpace(configKey)
	if key == "" {
		return defaultKey
	}
	return key
}

var (
	// Гарантирует однократный запуск проверки обновления за все время работы приложения
	updateOnce sync.Once
	// Потокобезопасно хранит результат проверки (вместо mutex)
	updatePointer atomic.Pointer[string]
)

// Запрашивает последний номер релиза из GitHub и сохраняет в переменную
func fetchLatestVersion() {
	// Итоговая версия (по умолчанию пустая, если запрос не удался)
	version := ""
	// Сохраняем результат при выходе из функци
	// nil во время проверке (после инициализации) и пустой при ошибке (после вызова Store)
	defer func() { updatePointer.Store(&version) }()
	// Ограничиваем весь HTTP-запрос тремя секундами, чтобы не зависнуть без интернета
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	// Завершаем таймер контекста после завершения функции
	defer cancel()
	// Формируем GET-запрос к GitHub API
	url := "https://api.github.com/repos/Lifailon/lazyjournal/releases/latest"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return
	}
	request.Header.Set("User-Agent", "lazyjournal")
	// Выполняем запрос через стандартный HTTP-клиент
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return
	}
	// Закрываем тело ответа после обработки
	defer func() { _ = response.Body.Close() }()
	// Проверяем статус ответа на 200 OK
	if response.StatusCode != http.StatusOK {
		return
	}
	// Описываем минимальную структуру ответа
	var release struct {
		TagName string `json:"tag_name"`
	}
	// Парсим JSON-ответ и заполняем структуру release по указателю
	if json.NewDecoder(response.Body).Decode(&release) != nil {
		return
	}
	version = release.TagName
}

// Запускает проверку версии и обновляет текущий статус для справки
func (app *App) versionStatus(g *gocui.Gui) string {
	updateOnce.Do(func() {
		// Выполняем запрос в отдельной горутине, чтобы не блокировать интерфейс
		go func() {
			// Получаем последнюю версию из GitHub с сохраняем результат в updatePointer
			fetchLatestVersion()
			// Планируем перерисовку окна Help с новым статусом
			g.Update(func(g *gocui.Gui) error {
				// Не перерисовываем, если пользователь уже закрыл справку
				if _, err := g.View("help"); err != nil {
					return nil
				}
				app.showInterfaceHelp(g)
				return nil
			})
		}()
	})
	// При первом открытии возвращяет nil
	// После ответа от GitHub вызывается showInterfaceHelp(), где повторно заходим в этот блок и возвращяем номер версии или ""
	latest := updatePointer.Load()
	switch {
	case latest == nil:
		return "\033[2mChecking for updates...\033[0m"
	case *latest == "":
		return "\033[31mUpdate check failed\033[0m"
	case *latest == strings.TrimPrefix(appVersion, "v"):
		return "\033[32mUp to date\033[0m"
	default:
		return "🚀 \033[33mUpdate available: " + *latest + "\033[0m"
	}
}

// Интерфейс справки (F1)
func (app *App) showInterfaceHelp(g *gocui.Gui) {
	// Получаем размеры терминала
	maxX, maxY := g.Size()
	// Размеры окна help (ширина, высота)
	width, height := 108, 48
	// Вычисляем координаты для центрального расположения
	x0 := (maxX - width) / 2
	y0 := (maxY - height) / 2
	x1 := x0 + width
	y1 := y0 + height
	helpView, err := g.SetView("help", x0, y0, x1, y1, 0)
	if err != nil && !errors.Is(err, gocui.ErrUnknownView) {
		return
	}
	helpView.Title = " Help "
	helpView.Autoscroll = true
	helpView.Wrap = true
	helpView.FrameColor = app.selectedFrameColor
	helpView.TitleColor = app.selectedTitleColor
	helpView.Clear()
	_, _ = fmt.Fprintln(helpView)
	helpLogo := []string{
		"🦥                                   ███████                                           ████",
		"██       ▄▄▄▄▄   ▄▄▄▄▄▄   ▄▄   ▄▄        ██    ▄▄▄▄   ▄▄  ▄▄  ▄▄ ▄▄   ▄▄▄▄▄    ▄▄▄▄▄     ██",
		"██       ▀▀▀▀██  ▀▀▀██▀   ██   ██        ██  ▄█▀▀▀██  ██  ██  ███▀██  ██▀▀██   ▀▀▀▀██    ██",
		"██      ▄█▀▀▀██   ▄█▀     ██   ██    ▄   ██  ██   ██  ██  ██  ██      ██  ██  ▄█▀▀▀██    ██",
		"██████  ▀██████  ██████   ▀█████▀    ▀████▀  ▀████▀   ▀█████  ██      ██  ██  ▀██████  ██████",
		"                               ██",
		"                          ▄    ██",
		"                          ▀████▀",
	}
	const helpLogoWordSplit = 34
	for _, row := range helpLogo {
		r := []rune(row)
		if len(r) > helpLogoWordSplit {
			_, _ = fmt.Fprintln(helpView, "       \033[32m"+string(r[:helpLogoWordSplit])+"\033[36m"+string(r[helpLogoWordSplit:])+"\033[0m")
		} else {
			_, _ = fmt.Fprintln(helpView, "       \033[32m"+row+"\033[0m")
		}
	}
	_, _ = fmt.Fprintln(helpView, "\n    Version: "+app.wordColor(appVersion)+" · "+app.versionStatus(g))
	_, _ = fmt.Fprintln(helpView, "\n    Description of hotkeys:")
	_, _ = fmt.Fprintf(helpView, "\n      %s - interface for ssh manager and contexts switching.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.ShowManager, "f2")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - switch to next window.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchWindow, "tab")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - return to previous window.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.BackSwitchWindows, "shift+tab")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s and %s - move up and down through all journal lists and log output,\n",
		hotkeyColor("[▲]")+","+hotkeyColor("PgUp")+","+hotkeyColor(hotkeyValue(config.Hotkeys.Up, "k")),
		hotkeyColor("[▼]")+","+hotkeyColor("PgDown")+","+hotkeyColor(hotkeyValue(config.Hotkeys.Down, "j")),
	)
	_, _ = fmt.Fprintln(helpView, "      as well as changing the filtering mode in the filter window.")
	_, _ = fmt.Fprintf(helpView, "      %s and %s - quickly move up and down through all lists and logs.\n",
		hotkeyColor("Shift+[▲]")+","+hotkeyColor("Alt+[▲]"),
		hotkeyColor("Shift+[▼]")+","+hotkeyColor("Alt+[▼]"),
	)
	_, _ = fmt.Fprintln(helpView, "      every 10 or 100 lines (500 for log output).")
	_, _ = fmt.Fprintf(helpView, "      %s and %s - quickly move up and down (like Vim and alternative for macOS).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.QuickUp, "shift+k"))+","+hotkeyColor(hotkeyValue(config.Hotkeys.VeryQuickUp, "ctrl+k")),
		hotkeyColor(hotkeyValue(config.Hotkeys.QuickDown, "shift+j"))+","+hotkeyColor(hotkeyValue(config.Hotkeys.VeryQuickDown, "ctrl+j")))
	_, _ = fmt.Fprintf(helpView, "      %s and %s - switch between journal lists in the selected window and change the date\n",
		hotkeyColor("[◄]")+","+hotkeyColor(hotkeyValue(config.Hotkeys.Left, "h")),
		hotkeyColor("[►]")+","+hotkeyColor(hotkeyValue(config.Hotkeys.Right, "l")))
	_, _ = fmt.Fprintln(helpView, "      in the filter window.")
	_, _ = fmt.Fprintf(helpView, "      %s - disable filtering by date.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.DisableFilterByDate, "delete")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - load a log from the list window or return to the previous window from the filter window.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.LoadJournal, "enter")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - go to the filter window from the current list window or logs window.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.GoToFilter, "/")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - go to the end of the log.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.GoToEnd, "ctrl+e")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - go to the top of the log.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.GoToTop, "ctrl+a")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the number of log lines to output (range: 200-200000, default: %s).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.TailModeLess, "["))+","+hotkeyColor(hotkeyValue(config.Hotkeys.TailModeMore, "]")), app.logViewCount,
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the update interval of the log output (range: 2-10, default: %d).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.UpdateIntervalLess, "{"))+","+hotkeyColor(hotkeyValue(config.Hotkeys.UpdateIntervalMore, "}")), app.logUpdateSeconds,
	)
	_, _ = fmt.Fprintf(helpView, "      %s - disable streaming of new events (log is loaded once without update).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.AutoUpdateJournal, "ctrl+u")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - update the current log output manually (relevant in disable streaming mode).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.UpdateJournal, "ctrl+r")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - update all log lists.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.UpdateLists, "ctrl+q")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - enable or disable ignore case when filtering.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchIgnoreCaseFilter, "ctrl+i")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - enable or disable log highlighting.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchColorMode, "ctrl+w")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the filtering priority for journald logs or the level for Windows Events.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchPriority, "ctrl+p")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the system boot period for journald log filtering (all, current or previous).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchSystemBootPeriod, "ctrl+b")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the Docker log reading mode (sources: stream or json file).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchDockerMode, "ctrl+d")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the Docker log stream display mode (all, stdout or stderr only).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchStreamMode, "ctrl+s")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - enable or disable built-in timestamp for Docker and Kubernetes logs.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.TimestampShow, "ctrl+t")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - change the Kubernetes pods log mode (current or previous).\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.SwitchKubePreviousPods, "ctrl+o")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - copy the visible text from the log window to the clipboard.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.CopyToClipboard, "shift+c")),
	)
	_, _ = fmt.Fprintf(helpView, "      %s - clear input text in the filter window or exit.\n",
		hotkeyColor(hotkeyValue(config.Hotkeys.Exit, "ctrl+c")),
	)
	_, _ = fmt.Fprintln(helpView, "\n    Source code: "+app.wordColor("https://github.com/Lifailon/lazyjournal"))
}

func (app *App) closeHelp(g *gocui.Gui) {
	if err := g.DeleteView("help"); err != nil {
		return
	}
}

// Интерфейс ошибки
func (app *App) showInterfaceInfo(g *gocui.Gui, errInfo bool, text string) {
	maxX, maxY := g.Size()
	width, height := 70, 4
	x0 := (maxX - width) - 5
	y0 := (maxY - height) - 3
	x1 := x0 + width
	y1 := y0 + height
	helpView, err := g.SetView("info", x0, y0, x1, y1, 0)
	if err != nil && !errors.Is(err, gocui.ErrUnknownView) {
		return
	}
	if errInfo {
		helpView.Title = " Error "
		helpView.FrameColor = app.errorColor
		helpView.TitleColor = app.errorColor
	} else {
		helpView.Title = " Info "
		helpView.FrameColor = app.selectedFrameColor
		helpView.TitleColor = app.selectedTitleColor
	}
	helpView.Wrap = true
	helpView.Clear()
	_, _ = fmt.Fprintln(helpView, text)
}

// Закрытие интерфейс ошибки
func (app *App) closeInfo(g *gocui.Gui) {
	if err := g.DeleteView("info"); err != nil {
		return
	}
}

// Интерфейс менеджера (F2)
func (app *App) showInterfaceManager(g *gocui.Gui) {
	maxX, maxY := g.Size()
	width, height := 108, 42
	x0 := (maxX - width) / 2
	y0 := (maxY - height) / 2
	x1 := x0 + width
	y1 := y0 + height
	managerView, err := g.SetView("manager", x0, y0, x1, y1, 0)
	if err != nil && !errors.Is(err, gocui.ErrUnknownView) {
		return
	}
	managerView.FrameColor = gocui.ColorDefault
	managerView.TitleColor = app.selectedTitleColor
	managerView.Clear()

	midX := x0 + (width / 2)
	midY := y0 + (height / 2)

	if v, err := g.SetView("sshManager", x0+1, y0+1, midX-1, midY-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return
		}
		v.Title = " SSH Hosts "
		v.Highlight = true
		v.Wrap = false
		v.Autoscroll = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		v.SelFgColor = app.selectedForegroundColor
		v.SelBgColor = app.selectedBackgroundColor
		v.Clear()
		sshHosts := []string{"localhost"}
		sshHosts = append(sshHosts, config.Ssh.Hosts...)
		for _, sshHost := range sshHosts {
			_, _ = fmt.Fprintln(v, sshHost)
		}
	}

	if v, err := g.SetView("dockerContextManager", midX, y0+1, x1-1, midY-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return
		}
		v.Title = " Docker Contexts "
		v.Highlight = true
		v.Wrap = false
		v.Autoscroll = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		v.SelFgColor = app.selectedForegroundColor
		v.SelBgColor = app.selectedBackgroundColor
		v.Clear()
		contexts := app.getDockerContext()
		for _, ctx := range contexts {
			_, _ = fmt.Fprintln(v, ctx)
		}
	}

	if v, err := g.SetView("kubernetesContextManager", x0+1, midY, midX-1, y1-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return
		}
		v.Title = " Kubernetes Contexts "
		v.Highlight = true
		v.Wrap = false
		v.Autoscroll = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		v.SelFgColor = app.selectedForegroundColor
		v.SelBgColor = app.selectedBackgroundColor
		v.Clear()
		contexts := app.getKubernetesContext()
		for _, ctx := range contexts {
			_, _ = fmt.Fprintln(v, ctx)
		}
	}

	if v, err := g.SetView("kubernetesNamespaceManager", midX, midY, x1-1, y1-1, 0); err != nil {
		if !errors.Is(err, gocui.ErrUnknownView) {
			return
		}
		v.Title = " Kubernetes Namespaces "
		v.Highlight = true
		v.Wrap = false
		v.Autoscroll = true
		v.FrameColor = app.frameColor
		v.TitleColor = app.titleColor
		v.SelFgColor = app.selectedForegroundColor
		v.SelBgColor = app.selectedBackgroundColor
		namespaces := app.getKubernetesNamespace()
		for _, ns := range namespaces {
			_, _ = fmt.Fprintln(v, ns)
		}
	}
}

// Функция для удаления всех окон менеджера ssh/контектов
func (app *App) closeManager(g *gocui.Gui) {
	if err := g.DeleteView("manager"); err != nil {
		return
	}
	if err := g.DeleteView("sshManager"); err != nil {
		return
	}
	if err := g.DeleteView("dockerContextManager"); err != nil {
		return
	}
	if err := g.DeleteView("kubernetesContextManager"); err != nil {
		return
	}
	if err := g.DeleteView("kubernetesNamespaceManager"); err != nil {
		return
	}
}

// Возвращает фокус на основное окно после закрытия менеджера ssh/контектов (Esc)
func (app *App) restoreMainFocus(g *gocui.Gui) {
	candidates := []string{app.globalCurrentView, "logs", "docker", "varLogs", "services", "filterList"}
	for _, name := range candidates {
		if name == "" {
			continue
		}
		restoredView, err := g.SetCurrentView(name)
		if err != nil {
			continue
		}
		restoredView.FrameColor = app.selectedFrameColor
		restoredView.TitleColor = app.selectedTitleColor
		app.globalCurrentView = name
		return
	}
}

// Функция для перемещения курсора вверх в менеджере ssh/контектов
func (app *App) moveCursorUp(g *gocui.Gui, v *gocui.View) error {
	if v == nil {
		return nil
	}
	ox, oy := v.Origin()
	cx, cy := v.Cursor()
	if err := v.SetCursor(cx, cy-1); err != nil && oy > 0 {
		if err := v.SetOrigin(ox, oy-1); err != nil {
			return nil
		}
	}
	return nil
}

// Функция для перемещения курсора вниз в менеджере ssh/контектов
func (app *App) moveCursorDown(g *gocui.Gui, v *gocui.View) error {
	if v == nil {
		return nil
	}
	cx, cy := v.Cursor()
	line, _ := v.Line(cy + 1)
	if line != "" {
		if err := v.SetCursor(cx, cy+1); err != nil {
			ox, oy := v.Origin()
			if err := v.SetOrigin(ox, oy+1); err != nil {
				return nil
			}
		}
	}
	return nil
}

// Функция для получения выбранной строки
func (app *App) getSelectedLine(g *gocui.Gui, v *gocui.View) error {
	_, cy := v.Cursor()
	line, err := v.Line(cy)
	if err != nil {
		return nil
	}
	// Обновляем значения
	switch g.CurrentView().Name() {
	case "sshManager":
		lastOS := app.getOS
		if line == "localhost" {
			app.sshMode = false
			app.sshStatus = "false"
			// Определяем локальную ОС
			app.getOS = runtime.GOOS
		} else {
			// Включаем ssh режим и определяем параметры
			app.sshMode = true
			app.sshOptions = strings.Split(line, " ")
			app.sshStatus = app.sshOptions[0]
			// Определяем удаленную ОС
			getOS, err := app.remoteGetOS()
			if err != nil {
				app.sshMode = false
				app.sshStatus = "false"
				app.getOS = runtime.GOOS
				if !app.testMode {
					go func() {
						errorText := err.Error()
						app.showInterfaceInfo(g, true, errorText)
						time.Sleep(5 * time.Second)
						app.closeInfo(g)
					}()
				}
			} else {
				app.getOS = getOS
			}
		}
		// Требуется перерисовка окон при смене ОС
		if lastOS == "windows" && app.getOS != "windows" || lastOS != "windows" && app.getOS == "windows" {
			// Удаляем старые окна
			if err := g.DeleteView("services"); err != nil {
				return nil
			}
			if err := g.DeleteView("varLogs"); err != nil {
				return nil
			}
			// Создаем окна заново
			if err := app.layout(g); err != nil {
				log.Panicln(err)
			}
			// Обновляем названия окон
			if app.getOS == "windows" {
				app.selectPath = "ProgramFiles"
			} else {
				app.selectUnits = "services"
				app.selectPath = "varlog"
			}
		}
		// Обновляем списки сервисов и файлов
		if app.getOS != "windows" {
			app.loadServices(app.selectUnits)
			app.loadFiles(app.selectPath)
		} else {
			v, err := g.View("services")
			if err != nil {
				log.Panicln(err)
			}
			v.Title = " Windows Events (0) "
			v.Clear()
			app.loadWinEvents()
			app.loadWinFiles(app.selectPath)
		}
		// Обновляем все списки в менеджере (что бы загрузить удаленный список контекстов Docker и Kubernetes)
		app.closeManager(g)
		app.showInterfaceManager(g)
		// closeManager удаляет сфокусированное окно. Без нового фокуса стрелки
		// продолжают попадать в старый sshManager, которого уже нет на экране.
		sshView, err := g.SetCurrentView("sshManager")
		if err != nil {
			return err
		}
		sshView.FrameColor = app.selectedFrameColor
		sshView.TitleColor = app.selectedTitleColor
		// Сбрасываем контексты
		app.dockerContext = "default"
		app.kubernetesContext = "default"
		app.kubernetesNamespace = "--all-namespaces"
	case "dockerContextManager":
		app.dockerContext = line
	case "kubernetesContextManager":
		app.kubernetesContext = line
	case "kubernetesNamespaceManager":
		app.kubernetesNamespaceStatus = line
		if line == "all" {
			app.kubernetesNamespace = "--all-namespaces"
		} else {
			app.kubernetesNamespace = "--namespace=" + line
		}
	}
	// Обновляем список контейнеров
	app.loadDockerContainer(app.selectContainerizationSystem)
	// Обновляем статус
	app.updateStatus()
	return nil
}

// Функция для переключения окон в менеджере ssh/контектов (3-й параметр содержит массив окон и определяет направление - tab/shift+tab)
func (app *App) nextViewManager(g *gocui.Gui, v *gocui.View, views []string) error {
	// Сбрасываем цвета у всех окон
	for _, name := range views {
		if view, err := g.View(name); err == nil {
			view.FrameColor = app.frameColor
			view.TitleColor = app.titleColor
		}
	}
	// Ищем индекс текущего окна
	currentName := v.Name()
	nextIndex := 0
	for i, name := range views {
		if name == currentName {
			nextIndex = (i + 1) % len(views)
			break
		}
	}
	// Получаем имя следующего окна
	nextName := views[nextIndex]
	// Устанавливаем фокус на новое окно
	nextView, err := g.SetCurrentView(nextName)
	if err != nil {
		return err
	}
	nextView.FrameColor = app.selectedFrameColor
	nextView.TitleColor = app.selectedTitleColor
	return nil
}

// Функция для получения списка контекстов Docker
func (app *App) getDockerContext() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := app.command("Loading docker context list", ctx, "docker", "context", "ls", "-q")
	context, err := cmd.Output()
	if err == nil {
		strCtx := string(context)
		return strings.Split(strCtx, "\n")
	}
	return nil
}

// Функция для получения списка контекстов Kubernetes
func (app *App) getKubernetesContext() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := app.command(
		"Loading kubernetes context list",
		ctx,
		"kubectl", "config", "get-contexts", "-o", "name",
	)
	context, err := cmd.Output()
	if err == nil {
		strCtx := string(context)
		return strings.Split(strCtx, "\n")
	}
	return nil
}

// Функция для получения списка контекстов Kubernetes
func (app *App) getKubernetesNamespace() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := app.command(
		"Loading kubernetes namespace list",
		ctx,
		"kubectl", "get", "namespace", "-o", "name",
	)
	namespace, err := cmd.Output()
	if err == nil {
		strNs := string(namespace)
		strNs = strings.ReplaceAll(strNs, "namespace/", "")
		arrNsAll := strings.Split(strNs, "\n")
		arrNs := []string{"all"}
		arrNs = append(arrNs, arrNsAll...)
		return arrNs
	}
	return nil
}

// Функции для переключения количества строк для вывода логов

func (app *App) setCountLogViewUp(g *gocui.Gui, v *gocui.View) error {
	switch app.logViewCount {
	case "200":
		app.logViewCount = "500"
	case "500":
		app.logViewCount = "1000"
	case "1000":
		app.logViewCount = "5000"
	case "5000":
		app.logViewCount = "10000"
	case "10000":
		app.logViewCount = "20000"
	case "20000":
		app.logViewCount = "30000"
	case "30000":
		app.logViewCount = "40000"
	case "40000":
		app.logViewCount = "50000"
	case "50000":
		app.logViewCount = "100000"
	case "100000":
		app.logViewCount = "150000"
	case "150000":
		app.logViewCount = "200000"
	case "200000":
		app.logViewCount = "200000"
	}
	// Загружаем журнал заново
	app.updateLogOutput(true)
	// Обновляем статус
	app.updateStatus()
	return nil
}

func (app *App) setCountLogViewDown(g *gocui.Gui, v *gocui.View) error {
	switch app.logViewCount {
	case "200000":
		app.logViewCount = "150000"
	case "150000":
		app.logViewCount = "100000"
	case "100000":
		app.logViewCount = "50000"
	case "50000":
		app.logViewCount = "40000"
	case "40000":
		app.logViewCount = "30000"
	case "30000":
		app.logViewCount = "20000"
	case "20000":
		app.logViewCount = "10000"
	case "10000":
		app.logViewCount = "5000"
	case "5000":
		app.logViewCount = "1000"
	case "1000":
		app.logViewCount = "500"
	case "500":
		app.logViewCount = "200"
	case "200":
		app.logViewCount = "200"
	}
	app.updateLogOutput(true)
	app.updateStatus()
	return nil
}

// Функция для переключения режима фильтрации (вверх)
func (app *App) setFilterModeUp(g *gocui.Gui, v *gocui.View) error {
	selectedFilter, err := g.View("filter")
	if err != nil {
		log.Panicln(err)
	}
	switch selectedFilter.Title {
	case "Filter (Exact)":
		selectedFilter.Title = "Filter (Fuzzy)"
		app.selectFilterMode = "fuzzy"
		selectedFilter.TitleColor = mapColorFromConfig["blue"]
	case "Filter (Fuzzy)":
		selectedFilter.Title = "Filter (Regex)"
		app.selectFilterMode = "regex"
		selectedFilter.TitleColor = mapColorFromConfig["yellow"]
	case "Filter (Regex)":
		// Фиксируем название
		selectedFilter.Title = "Filter (Timestamp)"
		app.selectFilterMode = "timestamp"
		// Создаем два новых окна
		maxX, _ := g.Size()
		leftPanelWidth := maxX / 4
		filterWidth := (maxX - leftPanelWidth - 1) / 2
		if v, err := g.SetView("sinceFilter", leftPanelWidth+1, 0, leftPanelWidth+1+filterWidth, 2, 0); err != nil {
			v.Title = "Since date"
			v.Editable = true
			v.Wrap = true
			// Обработка времени и даты
			v.Editor = app.timestampFilterEditor("sinceFilter")
			// Изменить цвет окна
			v.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, true)
			v.TitleColor = app.selectedTitleColor
			// Выбираем новое окно
			if _, err := g.SetCurrentView("sinceFilter"); err != nil {
				return nil
			}
			// Возобновляет текст из переменной
			_, _ = fmt.Fprint(v, app.sinceFilterText)
			// Корректируем позицию курсора
			if err = v.SetCursor(len(app.sinceFilterText), 0); err != nil {
				return nil
			}
		}
		if v2, err := g.SetView("untilFilter", leftPanelWidth+1+filterWidth+1, 0, maxX-1, 2, 0); err != nil {
			v2.Title = "Until date"
			v2.Editable = true
			v2.Wrap = true
			v2.Editor = app.timestampFilterEditor("untilFilter")
			v2.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
			_, _ = fmt.Fprint(v2, app.untilFilterText)
			if err = v2.SetCursor(len(app.untilFilterText), 0); err != nil {
				return nil
			}
		}
	case "Filter (Timestamp)":
		// Удаляем временные два окна
		if err = g.DeleteView("sinceFilter"); err != nil {
			return nil
		}
		if err = g.DeleteView("untilFilter"); err != nil {
			return nil
		}
		// Возвращяем фокус и цвет назад
		if _, err := g.SetCurrentView("filter"); err != nil {
			return nil
		}
		v.FrameColor = app.selectedFrameColor
		v.TitleColor = app.selectedTitleColor
		selectedFilter.Title = "Filter (Exact)"
		app.selectFilterMode = "exact"
		selectedFilter.TitleColor = mapColorFromConfig["default"]
	}
	// Сбрасываем красный цвет в случае ошибки регулярного выражения при смене режима фильтрации (#95)
	if app.selectFilterMode != "regex" {
		selectedFilter.FrameColor = app.selectedFrameColor
	}
	if app.selectFilterMode == "timestamp" {
	} else {
		app.applyFilter(false)
	}
	return nil
}

// Функция для переключения режима фильтрации (вниз)
func (app *App) setFilterModeDown(g *gocui.Gui, v *gocui.View) error {
	selectedFilter, err := g.View("filter")
	if err != nil {
		log.Panicln(err)
	}
	switch selectedFilter.Title {
	case "Filter (Exact)":
		selectedFilter.Title = "Filter (Timestamp)"
		app.selectFilterMode = "timestamp"
		maxX, _ := g.Size()
		leftPanelWidth := maxX / 4
		filterWidth := (maxX - leftPanelWidth - 1) / 2
		if v, err := g.SetView("sinceFilter", leftPanelWidth+1, 0, leftPanelWidth+1+filterWidth, 2, 0); err != nil {
			v.Title = "Since date"
			v.Editable = true
			v.Wrap = true
			v.Editor = app.timestampFilterEditor("sinceFilter")
			v.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, true)
			v.TitleColor = app.selectedTitleColor
			if _, err := g.SetCurrentView("sinceFilter"); err != nil {
				return nil
			}
			_, _ = fmt.Fprint(v, app.sinceFilterText)
			if err = v.SetCursor(len(app.sinceFilterText), 0); err != nil {
				return nil
			}
		}
		if v2, err := g.SetView("untilFilter", leftPanelWidth+1+filterWidth+1, 0, maxX-1, 2, 0); err != nil {
			v2.Title = "Until date"
			v2.Editable = true
			v2.Wrap = true
			v2.Editor = app.timestampFilterEditor("untilFilter")
			v2.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
			_, _ = fmt.Fprint(v2, app.untilFilterText)
			if err = v2.SetCursor(len(app.untilFilterText), 0); err != nil {
				return nil
			}
		}
	case "Filter (Timestamp)":
		if err = g.DeleteView("sinceFilter"); err != nil {
			return nil
		}
		if err = g.DeleteView("untilFilter"); err != nil {
			return nil
		}
		if _, err := g.SetCurrentView("filter"); err != nil {
			return nil
		}
		v.FrameColor = app.selectedFrameColor
		v.TitleColor = app.selectedTitleColor
		selectedFilter.Title = "Filter (Regex)"
		app.selectFilterMode = "regex"
		selectedFilter.TitleColor = mapColorFromConfig["yellow"]
	case "Filter (Regex)":
		selectedFilter.Title = "Filter (Fuzzy)"
		app.selectFilterMode = "fuzzy"
		selectedFilter.TitleColor = mapColorFromConfig["blue"]
	case "Filter (Fuzzy)":
		selectedFilter.Title = "Filter (Exact)"
		app.selectFilterMode = "exact"
		selectedFilter.TitleColor = mapColorFromConfig["default"]
	}
	// Сбрасываем красный цвет ошибки регулярного выражения при смене режима
	if app.selectFilterMode != "regex" {
		selectedFilter.FrameColor = app.selectedFrameColor
	}
	if app.selectFilterMode == "timestamp" {
	} else {
		app.applyFilter(false)
	}
	return nil
}

// Функции для переключения выбора журналов из journalctl

func (app *App) setUnitListRight(g *gocui.Gui, v *gocui.View) error {
	selectedServices, err := g.View("services")
	if err != nil {
		log.Panicln(err)
	}
	// Сбрасываем содержимое массива и положение курсора
	app.journals = app.journals[:0]
	app.startServices = 0
	app.selectedJournal = 0
	// Меняем журнал и обновляем список
	switch app.selectUnits {
	case "systemUnits":
		app.selectUnits = "userUnits"
		selectedServices.Title = " < User units (0) > "
		app.loadServices(app.selectUnits)
	case "userUnits":
		app.selectUnits = "systemJournals"
		selectedServices.Title = " < System journals (0) > "
		app.loadServices(app.selectUnits)
	case "systemJournals":
		app.selectUnits = "kernelBoot"
		selectedServices.Title = " < Kernel boot (0) > "
		app.loadServices(app.selectUnits)
	case "kernelBoot":
		app.selectUnits = "auditd"
		selectedServices.Title = " < Audit rules keys (0) > "
		app.loadServices(app.selectUnits)
	case "auditd":
		app.selectUnits = "systemUnits"
		selectedServices.Title = " < System units (0) > "
		app.loadServices(app.selectUnits)
	}
	return nil
}

func (app *App) setUnitListLeft(g *gocui.Gui, v *gocui.View) error {
	selectedServices, err := g.View("services")
	if err != nil {
		log.Panicln(err)
	}
	app.journals = app.journals[:0]
	app.startServices = 0
	app.selectedJournal = 0
	switch app.selectUnits {
	case "systemUnits":
		app.selectUnits = "auditd"
		selectedServices.Title = " < Audit rules keys (0) > "
		app.loadServices(app.selectUnits)
	case "auditd":
		app.selectUnits = "kernelBoot"
		selectedServices.Title = " < Kernel boot (0) > "
		app.loadServices(app.selectUnits)
	case "kernelBoot":
		app.selectUnits = "systemJournals"
		selectedServices.Title = " < System journals (0) > "
		app.loadServices(app.selectUnits)
	case "systemJournals":
		app.selectUnits = "userUnits"
		selectedServices.Title = " < User units (0) > "
		app.loadServices(app.selectUnits)
	case "userUnits":
		app.selectUnits = "systemUnits"
		selectedServices.Title = " < System units (0) > "
		app.loadServices(app.selectUnits)
	}
	return nil
}

// Функция для переключения выбора журналов файловой системы
func (app *App) setLogFilesListRight(g *gocui.Gui, v *gocui.View) error {
	selectedVarLog, err := g.View("varLogs")
	if err != nil {
		log.Panicln(err)
	}
	// Добавляем сообщение о загрузке журнала
	g.Update(func(g *gocui.Gui) error {
		selectedVarLog.Clear()
		_, _ = fmt.Fprintln(selectedVarLog, "Searching log files...")
		selectedVarLog.Highlight = false
		return nil
	})
	// Отключаем переключение списков
	app.keybindingsEnabled = false
	if err := app.setupKeybindings(); err != nil {
		log.Panicln("Error key bindings", err)
	}
	// Полсекундная задержка, для корректного обновления интерфейса после выполнения функции
	time.Sleep(500 * time.Millisecond)
	app.logfiles = app.logfiles[:0]
	app.startFiles = 0
	app.selectedFile = 0
	// Запускаем функцию загрузки журнала в горутине
	if app.getOS == "windows" {
		go func() {
			switch app.selectPath {
			case "ProgramFiles":
				app.selectPath = "ProgramData"
				selectedVarLog.Title = " < Program Data (0) > "
				app.loadWinFiles(app.selectPath)
			case "ProgramData":
				app.selectPath = "WindowsLogs"
				selectedVarLog.Title = " < Windows Logs (0) > "
				app.loadWinFiles(app.selectPath)
			case "WindowsLogs":
				app.selectPath = "WinCustomPath"
				selectedVarLog.Title = " < Custom Path (0) > "
				app.loadWinFiles(app.selectPath)
			case "WinCustomPath":
				app.selectPath = "ProgramFiles"
				selectedVarLog.Title = " < Program Files (0) > "
				app.loadWinFiles(app.selectPath)
			}
			// Включаем переключение списков
			app.keybindingsEnabled = true
			if err := app.setupKeybindings(); err != nil {
				log.Panicln(err)
			}
		}()
	} else {
		go func() {
			switch app.selectPath {
			case "varlog":
				app.selectPath = "customPath"
				selectedVarLog.Title = " < Custom path - " + app.customPath + " (0) > "
				app.loadFiles(app.selectPath)
			case "customPath":
				app.selectPath = "descriptor"
				selectedVarLog.Title = " < Process descriptor logs (0) > "
				app.loadFiles(app.selectPath)
			case "descriptor":
				app.selectPath = "varlog"
				selectedVarLog.Title = " < System var logs (0) > "
				app.loadFiles(app.selectPath)
			}
			// Включаем переключение списков
			app.keybindingsEnabled = true
			if err := app.setupKeybindings(); err != nil {
				log.Panicln("Error key bindings", err)
			}
		}()
	}
	return nil
}

func (app *App) setLogFilesListLeft(g *gocui.Gui, v *gocui.View) error {
	selectedVarLog, err := g.View("varLogs")
	if err != nil {
		log.Panicln(err)
	}
	g.Update(func(g *gocui.Gui) error {
		selectedVarLog.Clear()
		_, _ = fmt.Fprintln(selectedVarLog, "Searching log files...")
		selectedVarLog.Highlight = false
		return nil
	})
	app.keybindingsEnabled = false
	if err := app.setupKeybindings(); err != nil {
		log.Panicln("Error key bindings", err)
	}
	time.Sleep(500 * time.Millisecond)
	app.logfiles = app.logfiles[:0]
	app.startFiles = 0
	app.selectedFile = 0
	if app.getOS == "windows" {
		go func() {
			switch app.selectPath {
			case "ProgramFiles":
				app.selectPath = "WinCustomPath"
				selectedVarLog.Title = " < Custom Path (0) > "
				app.loadWinFiles(app.selectPath)
			case "WinCustomPath":
				app.selectPath = "WindowsLogs"
				selectedVarLog.Title = " < Windows Logs (0) > "
				app.loadWinFiles(app.selectPath)
			case "WindowsLogs":
				app.selectPath = "ProgramData"
				selectedVarLog.Title = " < Program Data (0) > "
				app.loadWinFiles(app.selectPath)
			case "ProgramData":
				app.selectPath = "ProgramFiles"
				selectedVarLog.Title = " < Program Files (0) > "
				app.loadWinFiles(app.selectPath)
			}
			app.keybindingsEnabled = true
			if err := app.setupKeybindings(); err != nil {
				log.Panicln("Error key bindings", err)
			}
		}()
	} else {
		go func() {
			switch app.selectPath {
			case "varlog":
				app.selectPath = "descriptor"
				selectedVarLog.Title = " < Process descriptor logs (0) > "
				app.loadFiles(app.selectPath)
			case "descriptor":
				app.selectPath = "customPath"
				selectedVarLog.Title = " < Custom path - " + app.customPath + " (0) > "
				app.loadFiles(app.selectPath)
			case "customPath":
				app.selectPath = "varlog"
				selectedVarLog.Title = " < System var logs (0) > "
				app.loadFiles(app.selectPath)
			}
			app.keybindingsEnabled = true
			if err := app.setupKeybindings(); err != nil {
				log.Panicln("Error key bindings", err)
			}
		}()
	}
	return nil
}

// Функция для переключения списков системы контейнеризации
func (app *App) setContainersListRight(g *gocui.Gui, v *gocui.View) error {
	selectedDocker, err := g.View("docker")
	if err != nil {
		log.Panicln(err)
	}
	app.dockerContainers = app.dockerContainers[:0]
	app.startDockerContainers = 0
	app.selectedDockerContainer = 0
	switch app.selectContainerizationSystem {
	case "docker":
		app.selectContainerizationSystem = "compose"
		selectedDocker.Title = " < Compose stacks (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	case "compose":
		app.selectContainerizationSystem = "podman"
		selectedDocker.Title = " < Podman containers (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	case "podman":
		app.selectContainerizationSystem = "kubernetes"
		selectedDocker.Title = " < Kubernetes pods (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	case "kubernetes":
		app.selectContainerizationSystem = "docker"
		selectedDocker.Title = " < Docker containers (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	}
	return nil
}

func (app *App) setContainersListLeft(g *gocui.Gui, v *gocui.View) error {
	selectedDocker, err := g.View("docker")
	if err != nil {
		log.Panicln(err)
	}
	app.dockerContainers = app.dockerContainers[:0]
	app.startDockerContainers = 0
	app.selectedDockerContainer = 0
	switch app.selectContainerizationSystem {
	case "docker":
		app.selectContainerizationSystem = "kubernetes"
		selectedDocker.Title = " < Kubernetes pods (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	case "kubernetes":
		app.selectContainerizationSystem = "podman"
		selectedDocker.Title = " < Podman containers (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	case "podman":
		app.selectContainerizationSystem = "compose"
		selectedDocker.Title = " < Compose stacks (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	case "compose":
		app.selectContainerizationSystem = "docker"
		selectedDocker.Title = " < Docker containers (0) > "
		app.loadDockerContainer(app.selectContainerizationSystem)
	}
	return nil
}

// Функция для переключения окон через Tab
func (app *App) nextView(g *gocui.Gui, v *gocui.View) error {
	selectedFilterList, err := g.View("filterList")
	if err != nil {
		log.Panicln(err)
	}
	selectedServices, err := g.View("services")
	if err != nil {
		log.Panicln(err)
	}
	selectedVarLog, err := g.View("varLogs")
	if err != nil {
		log.Panicln(err)
	}
	selectedDocker, err := g.View("docker")
	if err != nil {
		log.Panicln(err)
	}
	selectedFilter, err := g.View("filter")
	if err != nil {
		log.Panicln(err)
	}
	sinceFilter, err := g.View("sinceFilter")
	if err != nil {
		app.timestampFilterView = false
	} else {
		app.timestampFilterView = true
	}
	untilFilter, err := g.View("untilFilter")
	if err != nil {
		app.timestampFilterView = false
	} else {
		app.timestampFilterView = true
	}
	selectedLogs, err := g.View("logs")
	if err != nil {
		log.Panicln(err)
	}
	selectedScrollLogs, err := g.View("scrollLogs")
	if err != nil {
		log.Panicln(err)
	}
	currentView := g.CurrentView()
	var nextView string
	// Выставляем начальное окно
	if currentView == nil {
		nextView = "services"
	} else {
		cView := currentView.Name()
		// Проверяем активное окно
		views := []string{
			"filterList",
			"services",
			"varLogs",
			"docker",
			"filter",
			"sinceFilter",
			"untilFilter",
			"logs",
			"scrollLogs",
		}
		ok := slices.Contains(views, cView)
		if !ok {
			cView = app.globalCurrentView
		}
		switch cView {
		case "filterList":
			nextView = "services"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.selectedFrameColor
			selectedServices.TitleColor = app.selectedTitleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "services":
			nextView = "varLogs"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.selectedFrameColor
			selectedVarLog.TitleColor = app.selectedTitleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "varLogs":
			nextView = "docker"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.selectedFrameColor
			selectedDocker.TitleColor = app.selectedTitleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "docker":
			if app.timestampFilterView {
				nextView = "sinceFilter"
				selectedFilterList.FrameColor = app.frameColor
				selectedFilterList.TitleColor = app.titleColor
				selectedServices.FrameColor = app.journalListFrameColor
				selectedServices.TitleColor = app.titleColor
				selectedVarLog.FrameColor = app.fileSystemFrameColor
				selectedVarLog.TitleColor = app.titleColor
				selectedDocker.FrameColor = app.dockerFrameColor
				selectedDocker.TitleColor = app.titleColor
				sinceFilter.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, true)
				sinceFilter.TitleColor = app.selectedTitleColor
				untilFilter.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
				untilFilter.TitleColor = app.titleColor
				selectedLogs.FrameColor = app.frameColor
				selectedLogs.TitleColor = app.titleColor
				selectedScrollLogs.FrameColor = app.frameColor
			} else {
				nextView = "filter"
				selectedFilterList.FrameColor = app.frameColor
				selectedFilterList.TitleColor = app.titleColor
				selectedServices.FrameColor = app.journalListFrameColor
				selectedServices.TitleColor = app.titleColor
				selectedVarLog.FrameColor = app.fileSystemFrameColor
				selectedVarLog.TitleColor = app.titleColor
				selectedDocker.FrameColor = app.dockerFrameColor
				selectedDocker.TitleColor = app.titleColor
				selectedFilter.FrameColor = app.selectedFrameColor
				selectedLogs.FrameColor = app.frameColor
				selectedLogs.TitleColor = app.titleColor
				selectedScrollLogs.FrameColor = app.frameColor
			}
		case "sinceFilter":
			nextView = "untilFilter"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			sinceFilter.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, false)
			sinceFilter.TitleColor = app.titleColor
			untilFilter.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, true)
			untilFilter.TitleColor = app.selectedTitleColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "filter", "untilFilter":
			if app.timestampFilterView {
				sinceFilter.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, false)
				sinceFilter.TitleColor = app.titleColor
				untilFilter.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
				untilFilter.TitleColor = app.titleColor
			}
			nextView = "logs"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.selectedFrameColor
			selectedLogs.TitleColor = app.selectedTitleColor
			selectedScrollLogs.FrameColor = app.selectedFrameColor
		case "logs":
			nextView = "filterList"
			selectedFilterList.FrameColor = app.selectedFrameColor
			selectedFilterList.TitleColor = app.selectedTitleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		}
	}
	// Фиксируем название окна
	app.globalCurrentView = nextView
	// Устанавливаем новое активное окно
	if _, err := g.SetCurrentView(nextView); err != nil {
		return err
	}
	return nil
}

// Функция для переключения окон в обратном порядке через Shift+Tab
func (app *App) backView(g *gocui.Gui, v *gocui.View) error {
	selectedFilterList, err := g.View("filterList")
	if err != nil {
		log.Panicln(err)
	}
	selectedServices, err := g.View("services")
	if err != nil {
		log.Panicln(err)
	}
	selectedVarLog, err := g.View("varLogs")
	if err != nil {
		log.Panicln(err)
	}
	selectedDocker, err := g.View("docker")
	if err != nil {
		log.Panicln(err)
	}
	selectedFilter, err := g.View("filter")
	if err != nil {
		log.Panicln(err)
	}
	sinceFilter, err := g.View("sinceFilter")
	if err != nil {
		app.timestampFilterView = false
	} else {
		app.timestampFilterView = true
	}
	untilFilter, err := g.View("untilFilter")
	if err != nil {
		app.timestampFilterView = false
	} else {
		app.timestampFilterView = true
	}
	selectedLogs, err := g.View("logs")
	if err != nil {
		log.Panicln(err)
	}
	selectedScrollLogs, err := g.View("scrollLogs")
	if err != nil {
		log.Panicln(err)
	}
	currentView := g.CurrentView()
	var nextView string
	if currentView == nil {
		nextView = "services"
	} else {
		cView := currentView.Name()
		views := []string{
			"filterList",
			"services",
			"varLogs",
			"docker",
			"filter",
			"sinceFilter",
			"untilFilter",
			"logs",
			"scrollLogs",
		}
		ok := slices.Contains(views, cView)
		if !ok {
			cView = app.globalCurrentView
		}
		switch cView {
		case "filterList":
			nextView = "logs"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.selectedFrameColor
			selectedLogs.TitleColor = app.selectedTitleColor
			selectedScrollLogs.FrameColor = app.selectedFrameColor
		case "services":
			nextView = "filterList"
			selectedFilterList.FrameColor = app.selectedFrameColor
			selectedFilterList.TitleColor = app.selectedTitleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "logs":
			if app.timestampFilterView {
				nextView = "untilFilter"
				selectedFilterList.FrameColor = app.frameColor
				selectedFilterList.TitleColor = app.titleColor
				selectedServices.FrameColor = app.journalListFrameColor
				selectedServices.TitleColor = app.titleColor
				selectedVarLog.FrameColor = app.fileSystemFrameColor
				selectedVarLog.TitleColor = app.titleColor
				selectedDocker.FrameColor = app.dockerFrameColor
				selectedDocker.TitleColor = app.titleColor
				sinceFilter.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, false)
				sinceFilter.TitleColor = app.titleColor
				untilFilter.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, true)
				untilFilter.TitleColor = app.selectedTitleColor
				selectedLogs.FrameColor = app.frameColor
				selectedLogs.TitleColor = app.titleColor
				selectedScrollLogs.FrameColor = app.frameColor
			} else {
				nextView = "filter"
				selectedFilterList.FrameColor = app.frameColor
				selectedFilterList.TitleColor = app.titleColor
				selectedServices.FrameColor = app.journalListFrameColor
				selectedServices.TitleColor = app.titleColor
				selectedVarLog.FrameColor = app.fileSystemFrameColor
				selectedVarLog.TitleColor = app.titleColor
				selectedDocker.FrameColor = app.dockerFrameColor
				selectedDocker.TitleColor = app.titleColor
				selectedFilter.FrameColor = app.selectedFrameColor
				selectedLogs.FrameColor = app.frameColor
				selectedLogs.TitleColor = app.titleColor
				selectedScrollLogs.FrameColor = app.frameColor
			}
		case "untilFilter":
			nextView = "sinceFilter"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			sinceFilter.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, true)
			sinceFilter.TitleColor = app.selectedTitleColor
			untilFilter.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
			untilFilter.TitleColor = app.titleColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "filter", "sinceFilter":
			if app.timestampFilterView {
				sinceFilter.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, false)
				sinceFilter.TitleColor = app.titleColor
				untilFilter.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
				untilFilter.TitleColor = app.titleColor
			}
			nextView = "docker"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.selectedFrameColor
			selectedDocker.TitleColor = app.selectedTitleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "docker":
			nextView = "varLogs"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.journalListFrameColor
			selectedServices.TitleColor = app.titleColor
			selectedVarLog.FrameColor = app.selectedFrameColor
			selectedVarLog.TitleColor = app.selectedTitleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		case "varLogs":
			nextView = "services"
			selectedFilterList.FrameColor = app.frameColor
			selectedFilterList.TitleColor = app.titleColor
			selectedServices.FrameColor = app.selectedFrameColor
			selectedServices.TitleColor = app.selectedTitleColor
			selectedVarLog.FrameColor = app.fileSystemFrameColor
			selectedVarLog.TitleColor = app.titleColor
			selectedDocker.FrameColor = app.dockerFrameColor
			selectedDocker.TitleColor = app.titleColor
			selectedFilter.FrameColor = app.frameColor
			selectedLogs.FrameColor = app.frameColor
			selectedLogs.TitleColor = app.titleColor
			selectedScrollLogs.FrameColor = app.frameColor
		}
	}
	app.globalCurrentView = nextView
	if _, err := g.SetCurrentView(nextView); err != nil {
		return err
	}
	return nil
}

func (app *App) setSelectView(g *gocui.Gui, viewName string) error {
	// Сбрасываем цвет всех окон
	views := []string{
		"filterList",
		"services",
		"varLogs",
		"docker",
		"filter",
		"sinceFilter",
		"untilFilter",
		"logs",
	}
	for _, name := range views {
		if v, err := g.View(name); err == nil {
			switch name {
			case "sinceFilter":
				v.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, false)
			case "untilFilter":
				v.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, false)
			default:
				v.FrameColor = app.frameColor
			}
			// Исключение для tail
			if name != "logs" {
				v.TitleColor = app.titleColor
			}
		}
	}
	// Устанавливаем цвет для активного окна
	if v, err := g.View(viewName); err == nil {
		switch viewName {
		case "sinceFilter":
			v.FrameColor = app.dateFilterFrameColor(app.sinceDateFilterMode, true)
		case "untilFilter":
			v.FrameColor = app.dateFilterFrameColor(app.untilDateFilterMode, true)
		default:
			v.FrameColor = app.selectedFrameColor
		}
		if viewName != "logs" {
			v.TitleColor = app.selectedTitleColor
		}
	}
	// Устанавливаем фокус на активное окно
	_, err := g.SetCurrentView(viewName)
	return err
}

// ---------------------------------------- Clipboard ----------------------------------------

// Функция для копирования текста в буфер обмена с помощью ANSI-последовательности (#64)
// \x1b]...\x07   - вызов OSC (Operating System Command), которую терминал перехватывает, вместо вывода на экран
// 52             - номер команды, отвечающий за копирование в буфер обмена
// c              - куда копированить (системный буфер обмена)
// Текст кодируется в формат Base64, для безопасной передачи любых символы (переносы строк, UTF-8) через escape-последовательность
func syscallClipboard(s string) {
	if s == "" {
		return
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(s))
	_, _ = fmt.Fprintf(os.Stdout, "\x1b]52;c;%s\x07", b64)
}

// Функция для получения видимых строк в окне отображения логов после фильтрации и до покраски
func (app *App) getVisibleLogs(g *gocui.Gui, v *gocui.View) string {
	app.logStateMutex.Lock()
	defer app.logStateMutex.Unlock()
	if len(app.filteredLogLines) == 0 {
		return ""
	}
	// Вычисляем видимое число строк, если значение еще не определено
	height := app.logsViewHeight
	if height <= 0 {
		_, Y := g.Size()
		height = Y - 7
	}
	if height <= 0 {
		return ""
	}
	// Определяем срез строк (позицию начала и конец) в массиве буфера лога
	start := app.logScrollPos
	end := start + height
	if start < 0 {
		start = 0
	}
	if end > len(app.filteredLogLines) {
		end = len(app.filteredLogLines)
	}
	if start >= end {
		return ""
	}
	return strings.Join(app.filteredLogLines[start:end], "\n")
}

func (app *App) copyToClipboard(g *gocui.Gui, v *gocui.View) error {
	copyVisibleText := app.getVisibleLogs(g, v)
	clearCopyText := clearANSI(copyVisibleText)
	syscallClipboard(clearCopyText)
	return nil
}

// Функция для очистки ANSI-символов покраски (искомые слова после фильтрации)
func clearANSI(text string) string {
	var b strings.Builder
	// Заранее выделяем память под размер исходной строки, избегая аллокаций
	b.Grow(len(text))
	// Включает режим пропуска байт внутри кода покраски
	inSequence := false
	// Побайтово сканируем весь текст и ищем начало и конец ANSI-последовательности
	// for _, currentByte := range []byte(text) {
	for i := range len(text) {
		currentByte := text[i]
		// 0x1b - это ESC-символ (\x1b или \033)
		if currentByte == 0x1b {
			inSequence = true // включаем режим пропуска
			continue          // переходим к следующему байту
		}
		// Пропускаем все символы, относящиеся к покраске
		if inSequence {
			// ANSI-последовательность всегда заканчивается латинской буквой (чаще всего 'm')
			// Ищем букву и отключаем пропуск
			if (currentByte >= 'a' && currentByte <= 'z') || (currentByte >= 'A' && currentByte <= 'Z') {
				inSequence = false
			}
			continue
		}
		b.WriteByte(currentByte)
	}
	return b.String()
}

// ---------------------------------------- Exit ----------------------------------------

// Функция для выхода
func quit(g *gocui.Gui, v *gocui.View) error {
	return gocui.ErrQuit
}
