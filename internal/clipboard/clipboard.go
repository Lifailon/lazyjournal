package clipboard

import (
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

var (
	once       sync.Once
	cachedTool string
	cachedPath string
	cachedArgs []string
)

// Инициализация утилиты для копирования в буфер обмена
func initClipboard() {
	var commands [][]string
	// Определяем команду копирования в зависимоти от ОС
	switch runtime.GOOS {
	case "windows":
		commands = [][]string{
			{"powershell", "-NoProfile", "-NonInteractive", "-Command",
				"[Console]::InputEncoding = [System.Text.Encoding]::UTF8; Microsoft.PowerShell.Management\\Set-Clipboard -Value ([Console]::In.ReadToEnd())",
			},
			{"clip.exe"},
		}
	case "darwin":
		commands = [][]string{
			{"pbcopy"},
		}
	case "linux", "freebsd", "openbsd":
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			commands = append(commands, []string{"wl-copy"})
		}
		commands = append(commands,
			[]string{"xclip", "-selection", "clipboard"},
			[]string{"xsel", "--clipboard", "--input"},
		)
	}
	// Проверяем доступность утилиты в системе (извлекаем путь к исполняемому файлу)
	for _, cmd := range commands {
		if path, err := exec.LookPath(cmd[0]); err == nil {
			cachedTool = cmd[0]
			cachedPath = path
			cachedArgs = cmd[1:]
			return
		}
	}
}

func Copy(text string, logging bool) {
	// Инициализация утилиты выполняется один раз за все время работы приложения
	once.Do(initClipboard)
	// Если путь не пустой, выполняем команду
	if cachedPath != "" {
		cmd := exec.Command(cachedPath, cachedArgs...)
		cmd.Stdin = strings.NewReader(text)
		out, err := cmd.CombinedOutput()
		// Если нет ошибки выполнения, завершаем функцию
		if err == nil {
			return
		}
		if logging {
			slog.Debug("Failed to copy to clipboard", "tool", cachedTool, "path", cachedPath, "error", err, "output", strings.TrimSpace(string(out)))
		}
	}
	// Или выполняем копирование с помощью терминала
	if logging {
		slog.Debug("Using fallback clipboard", "tool", "OSC 52")
	}
	copyFallback(text)
}
