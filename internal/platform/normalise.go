package platform

import (
	"bytes"
	"os"
)

var bom = []byte("\xEF\xBB\xBF")

// NormaliseText puts bytes into the canonical engine form (AR-REQ-0110): UTF-8 without BOM, LF line
// endings and a final newline on non-empty content.
func NormaliseText(data []byte) []byte {
	data = bytes.TrimPrefix(data, bom)
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	return data
}

// AtomicWriteText writes text in canonical form: it normalises the bytes (AR-REQ-0110) and then
// performs the atomic write. Every engine write of a text file goes through this function.
func AtomicWriteText(path string, data []byte, perm os.FileMode) error {
	return AtomicWrite(path, NormaliseText(data), perm)
}
