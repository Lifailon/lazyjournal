package clipboard

import (
	"encoding/base64"
	"fmt"
	"os"
)

// Функция для копирования текста в буфер обмена с помощью ANSI-последовательности (#64)
// \x1b]...\x07   - вызов OSC (Operating System Command), которую терминал перехватывает, вместо вывода на экран
// 52             - номер команды, отвечающий за копирование в буфер обмена
// c              - куда копировать (системный буфер обмена)
// Текст кодируется в формат Base64, для безопасной передачи любых символов (переносы строк, UTF-8) через escape-последовательность
func copyFallback(text string) error {
	encodeText := base64.StdEncoding.EncodeToString([]byte(text))
	var seq string
	if os.Getenv("TMUX") != "" {
		seq = fmt.Sprintf("\x1bPtmux;\x1b\x1b]52;c;%s\x07\x1b\\", encodeText)
	} else {
		seq = fmt.Sprintf("\x1b]52;c;%s\x07", encodeText)
	}
	_, err := os.Stdout.WriteString(seq)
	return err
}
