package pty

import (
	"fmt"
	"strings"
)

// batchLine returns the command line with which Windows' cmd.exe runs a batch
// file. cmd.exe gives some characters a meaning even between quotes, so an
// argument with one of those is refused.
func batchLine(path string, args []string) (string, error) {
	var b strings.Builder
	b.WriteString(`cmd.exe /d /s /c "`) // /s: only the outermost quotes are removed
	for i, arg := range append([]string{path}, args...) {
		if strings.ContainsAny(arg, "\"%!\r\n") || strings.HasSuffix(arg, `\`) {
			return "", fmt.Errorf("cannot pass %q to %s", arg, path)
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(`"` + arg + `"`)
	}
	b.WriteByte('"')
	return b.String(), nil
}
