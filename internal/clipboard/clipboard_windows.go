//go:build windows

package clipboard

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	cfUnicodeText = 13     // CF_UNICODETEXT (формат UTF-16LE)
	gmemMoveable  = 0x0002 // GMEM_MOVEABLE (требуется для SetClipboardData)
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	emptyClipboard   = user32.NewProc("EmptyClipboard")
	setClipboardData = user32.NewProc("SetClipboardData")

	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	globalAlloc   = kernel32.NewProc("GlobalAlloc")
	globalFree    = kernel32.NewProc("GlobalFree")
	globalLock    = kernel32.NewProc("GlobalLock")
	globalUnlock  = kernel32.NewProc("GlobalUnlock")
	rtlMoveMemory = kernel32.NewProc("RtlMoveMemory")
)

func copyNative(text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// В Windows буфер обмена может быть кратковременно заблокирован другим окном, поэтому делаем несколько быстрых попыток открытия.
	var opened bool
	var lastErr error
	for range 5 {
		r, _, err := openClipboard.Call(0)
		if r != 0 {
			opened = true
			break
		}
		lastErr = err
		time.Sleep(10 * time.Millisecond)
	}
	if !opened {
		return fmt.Errorf("failed to open clipboard: %w", lastErr)
	}
	defer func() {
		_, _, _ = closeClipboard.Call()
	}()

	if r, _, err := emptyClipboard.Call(); r == 0 {
		return fmt.Errorf("EmptyClipboard failed: %w", err)
	}

	// Конвертируем Go-строку (UTF-8) в UTF-16 с завершающим нулевым символом
	utf16Chars, err := syscall.UTF16FromString(text)
	if err != nil {
		return fmt.Errorf("UTF16FromString failed: %w", err)
	}
	byteLen := uintptr(len(utf16Chars) * 2)

	// Выделяем перемещаемую глобальную память, которую заберет себе ОС
	hMem, _, err := globalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed: %w", err)
	}

	// Гарантируем освобождение памяти при любой ошибке до передачи ее в SetClipboardData
	ownedByOS := false
	defer func() {
		if !ownedByOS {
			_, _, _ = globalFree.Call(hMem)
		}
	}()

	ptr, _, err := globalLock.Call(hMem)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock failed: %w", err)
	}

	// Копируем данные напрямую через RtlMoveMemory без конвертации uintptr -> unsafe.Pointer
	_, _, _ = rtlMoveMemory.Call(
		ptr,
		uintptr(unsafe.Pointer(&utf16Chars[0])),
		byteLen,
	)
	_, _, _ = globalUnlock.Call(hMem)

	// Передаем владение памятью буферу обмена (после успеха GlobalFree вызывать нельзя).
	if r, _, err := setClipboardData.Call(cfUnicodeText, hMem); r == 0 {
		return fmt.Errorf("SetClipboardData failed: %w", err)
	}
	ownedByOS = true

	return nil
}
