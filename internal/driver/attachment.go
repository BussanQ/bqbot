package driver

import (
	"path/filepath"
	"strings"
	"unicode"
)

// FileMIME identifies an opaque chat file. Only validated image types can render inline.
const FileMIME = "application/octet-stream"

// ValidFileName accepts a single portable name suitable for a native save dialog.
func ValidFileName(name string) bool {
	return len(name) <= 255 && name != "." && filepath.IsLocal(name) && !strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}
