package gitprotocol

import (
	"strings"
	"unicode/utf8"
)

// DecodeUTF8Lossily emits one replacement per maximal invalid subpart.
// strings.ToValidUTF8 merges adjacent errors, while range replaces each byte.
func DecodeUTF8Lossily(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	var builder strings.Builder
	builder.Grow(len(data))
	for len(data) > 0 {
		decoded, size := utf8.DecodeRune(data)
		if decoded != utf8.RuneError || size > 1 {
			builder.Write(data[:size])
			data = data[size:]
			continue
		}
		builder.WriteRune(utf8.RuneError)
		// FullRune treats an invalid sequence as complete. Consume only
		// the prefix that could still have become a valid rune.
		for size < len(data) && !utf8.FullRune(data[:size+1]) {
			size++
		}
		data = data[size:]
	}
	return builder.String()
}
