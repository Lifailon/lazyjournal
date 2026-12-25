package clipboard

import (
	"fmt"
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
			// 1. Подключаем библиотеку Windows Forms
			// 2. Декодируем все входящие байты из stdin в UTF8
			// 3. Читаем текст с помощью [Console]::In.ReadToEnd() и отправляем в метод SetText
			{"powershell", "-NoProfile", "-NonInteractive", "-Sta", "-Command",
				"Add-Type -AssemblyName System.Windows.Forms; [Console]::InputEncoding = [System.Text.Encoding]::UTF8; [System.Windows.Forms.Clipboard]::SetText([Console]::In.ReadToEnd())",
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
	// В Windows используем нативное копирование в буфер обмена с помощью WinAPI
	if runtime.GOOS == "windows" {
		err := copyNative(text)
		// Если ошибка выполнения, используем PowerShell
		if err == nil {
			if logging {
				slog.Debug("Successfully copy to clipboard", "tool", "winapi")
			}
			return
		}
		if logging {
			slog.Error(
				"Failed copy to clipboard",
				"tool", "winapi",
				"error", err,
			)
		}
	}
	// Инициализация внешней утилиты (выполняется один раз за все время работы приложения)
	once.Do(initClipboard)
	// Если путь не пустой, выполняем команду
	if cachedPath != "" {
		cmd := exec.Command(cachedPath, cachedArgs...)
		cmd.Stdin = strings.NewReader(text)
		// Логируем команду один раз перед выполнением (формат как в main.go)
		if logging {
			attrs := []any{
				"action", "clipboard",
				"command", fmt.Sprintf("%s %s", cachedPath, strings.Join(cachedArgs, " ")),
			}
			slog.Info("exec", attrs...)
		}
		out, err := cmd.CombinedOutput()
		// Если нет ошибки выполнения, завершаем функцию
		if err == nil {
			if logging {
				slog.Debug("Successfully copy to clipboard", "tool", cachedTool)
			}
			return
		}
		if logging {
			slog.Error(
				"Failed copy to clipboard",
				"tool", cachedTool,
				"error", err, "output",
				strings.TrimSpace(string(out)),
			)
		}
	}
	// Или выполняем копирование с помощью терминала
	if logging {
		slog.Debug("Using fallback clipboard", "tool", "OSC 52")
	}
	copyFallback(text)
}
