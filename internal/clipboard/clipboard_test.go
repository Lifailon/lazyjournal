package clipboard

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Перехватывает вывод os.Stdout во время выполнения fn и возвращает буфер с записанным текстом
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	defer func() {
		os.Stdout = old
		_ = w.Close()
	}()

	fn()

	// Закрываем writer и читаем всё из pipe
	_ = w.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatalf("read from pipe: %v", err)
	}
	_ = r.Close()
	return buf.String()
}

// Перехватывает логи slog по умолчанию во время выполнения
func captureSlog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() {
		slog.SetDefault(old)
	})
	fn()
	return buf.String()
}

// Помечает sync.Once как уже выполненный, чтобы initClipboard не запускался повторно
func markOnceDone() {
	once.Do(func() {})
}

func TestCopyFallbackPlain(t *testing.T) {
	out := captureStdout(t, func() {
		if err := copyFallback("hello"); err != nil {
			t.Fatalf("copyFallback: %v", err)
		}
	})
	// base64.StdEncoding.EncodeToString([]byte("hello")) = "aGVsbG8="
	expected := "\x1b]52;c;aGVsbG8=\x07"
	if out != expected {
		t.Errorf("unexpected output: %q, want %q", out, expected)
	}
}

func TestCopyFallbackTmux(t *testing.T) {
	t.Setenv("TMUX", "1")
	out := captureStdout(t, func() {
		if err := copyFallback("hello"); err != nil {
			t.Fatalf("copyFallback: %v", err)
		}
	})
	expected := "\x1bPtmux;\x1b\x1b]52;c;aGVsbG8=\x07\x1b\\"
	if out != expected {
		t.Errorf("unexpected output: %q, want %q", out, expected)
	}
}

func TestCopyFallbackEmptyText(t *testing.T) {
	out := captureStdout(t, func() {
		if err := copyFallback(""); err != nil {
			t.Fatalf("copyFallback: %v", err)
		}
	})
	// base64 от пустой строки = ""
	expected := "\x1b]52;c;\x07"
	if out != expected {
		t.Errorf("unexpected output: %q, want %q", out, expected)
	}
}

func TestCopyDoesNotLogWhenLoggingDisabled(t *testing.T) {
	logged := captureSlog(t, func() {
		_ = captureStdout(t, func() {
			Copy("test", false)
		})
	})
	if strings.TrimSpace(logged) != "" {
		t.Errorf("expected no logs when logging=false, got: %q", logged)
	}
}

func TestCopyLogsWhenLoggingEnabled(t *testing.T) {
	logged := captureSlog(t, func() {
		_ = captureStdout(t, func() {
			Copy("test", true)
		})
	})
	if strings.TrimSpace(logged) == "" {
		t.Errorf("expected at least one log when logging=true")
	}
}

// Проверяет лог выполнения внешней команды
func TestCopyLogsExternalCommandOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on windows Copy uses native WinAPI clipboard, external command path is unreachable")
	}
	// Помечаем once как выполненный, чтобы initClipboard не инициализировал кэш заново
	markOnceDone()
	// Настраиваем ожидаемую утилиту (go) вручную
	cachedTool = "go"
	bin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go binary not found: %v", err)
	}
	cachedPath = bin
	cachedArgs = []string{"version"}

	logged := captureSlog(t, func() {
		_ = captureStdout(t, func() {
			Copy("test", true)
		})
	})
	if !strings.Contains(logged, "msg=exec") {
		t.Errorf("expected exec log entry, got: %q", logged)
	}
	if !strings.Contains(logged, "action=copy_to_clipboard") {
		t.Errorf("expected action=copy_to_clipboard, got: %q", logged)
	}
	if !strings.Contains(logged, "mode=clipboard") {
		t.Errorf("expected mode=clipboard, got: %q", logged)
	}
	if !strings.Contains(logged, "version") {
		t.Errorf("expected command with version arg, got: %q", logged)
	}
}

// Проверяет fallback при отсутствии внешней утилиты
func TestCopyFallsBackWhenExternalToolMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("on windows Copy uses native WinAPI clipboard, external command path is unreachable")
	}
	// Помечаем once как выполненный
	markOnceDone()
	// Настраиваем несуществующий путь
	missing := filepath.Join(t.TempDir(), "missing-tool")
	cachedTool = "missing-tool"
	cachedPath = missing
	cachedArgs = nil

	var stdout string
	logged := captureSlog(t, func() {
		stdout = captureStdout(t, func() {
			Copy("test", true)
		})
	})
	if !strings.Contains(logged, "Failed to copy to clipboard") {
		t.Errorf("expected Failed to copy to clipboard error log, got: %q", logged)
	}
	if !strings.Contains(stdout, "\x1b]52;c;") {
		t.Errorf("expected OSC 52 fallback output, got: %q", stdout)
	}
}

func TestInitClipboardRespectsOS(t *testing.T) {
	once = sync.Once{}
	initClipboard()
}
