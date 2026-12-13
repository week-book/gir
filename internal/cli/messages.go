package cli

import (
	"fmt"
	"io"

	"github.com/week-book/gir/internal/ui"
)

// Все сообщения gir в stderr начинаются с «gir:». Предупреждения — с «gir: предупреждение:»,
// ошибки верхнего уровня — с «gir:» красным (если stderr — терминал и цвет не отключён).

// warnf печатает предупреждение в w.
func warnf(w io.Writer, format string, a ...any) {
	color := ui.Enabled(w)
	_, _ = fmt.Fprintf(w, "%s %s\n", ui.Paint(color, ui.Yellow, "gir: предупреждение:"), fmt.Sprintf(format, a...))
}

// printError печатает ошибку верхнего уровня.
func printError(w io.Writer, err error) {
	color := ui.Enabled(w)
	_, _ = fmt.Fprintf(w, "%s %v\n", ui.Paint(color, ui.Red, "gir:"), err)
}
