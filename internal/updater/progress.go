package updater

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/caedis/gtnh-daily-updater/internal/downloader"
	"github.com/caedis/gtnh-daily-updater/internal/logging"
)

// newProgressPrinter returns a download progress callback: a live line on a
// terminal, otherwise one line per finished file.
func newProgressPrinter() func(downloader.Progress) {
	fd := int(os.Stdout.Fd())
	if logging.Verbose() || !term.IsTerminal(fd) {
		return func(p downloader.Progress) {
			if p.Finished != nil {
				logging.Infof("%s\n", finishedLine(p))
			}
		}
	}

	shown := 0
	return func(p downloader.Progress) {
		if p.Finished != nil {
			// Not verbose here, so this reaches only the log file.
			logging.Debugf("%s\n", finishedLine(p))
		}
		width, _, err := term.GetSize(fd)
		if err != nil || width < 2 {
			width = 80
		}
		// The last column stays empty so the line never wraps.
		width--
		line := ""
		if len(p.Active) > 0 {
			line = liveLine(p, width)
		}
		n := utf8.RuneCountInString(line)
		// Pad with spaces: old Windows consoles lack ANSI clear codes.
		pad := max(0, min(shown, width)-n)
		fmt.Fprintf(os.Stdout, "\r%s%s\r", line, strings.Repeat(" ", pad))
		shown = n
	}
}

// liveLine describes the longest-running file in at most width characters,
// shortening the filename first.
func liveLine(p downloader.Progress, width int) string {
	head := fmt.Sprintf("  [%d/%d] ", p.Completed, p.Total)
	if p.Failed > 0 {
		head += fmt.Sprintf("%d failed ", p.Failed)
	}
	head += formatBytes(int64(p.Speed)) + "/s | "

	f := p.Active[0]
	tail := " " + formatBytes(f.Downloaded)
	if f.Size > 0 {
		div, unit := byteUnit(f.Size)
		tail = fmt.Sprintf(" %.1f/%.1f %s", float64(f.Downloaded)/div, float64(f.Size)/div, unit)
	}
	if more := len(p.Active) - 1; more > 0 {
		tail += fmt.Sprintf(" (+%d more)", more)
	}

	name := truncate(f.Filename, max(8, width-len(head)-len(tail)))
	return truncate(head+name+tail, width)
}

// finishedLine describes the file that just finished.
func finishedLine(p downloader.Progress) string {
	f := p.Finished
	head := fmt.Sprintf("  [%d/%d] ", p.Completed+p.Failed, p.Total)
	switch {
	case f.Err != nil:
		return fmt.Sprintf("%sFAILED %s: %v", head, f.Filename, f.Err)
	case f.Cached:
		return fmt.Sprintf("%s%s (cached)", head, f.Filename)
	default:
		return fmt.Sprintf("%s%s (%s)", head, f.Filename, formatBytes(f.Size))
	}
}

func truncate(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width <= 3 {
		return string(r[:max(0, width)])
	}
	return string(r[:width-3]) + "..."
}

func byteUnit(n int64) (float64, string) {
	if n >= 1e6 {
		return 1e6, "MB"
	}
	return 1e3, "KB"
}

func formatBytes(n int64) string {
	div, unit := byteUnit(n)
	return fmt.Sprintf("%.1f %s", float64(n)/div, unit)
}
