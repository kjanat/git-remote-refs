package gitprotocol

import (
	"strings"
	"unicode/utf8"
)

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
		data = data[maximalInvalidSubpartLength(data):]
	}
	return builder.String()
}

func isContinuationByte(data []byte, index int) bool {
	return index < len(data) && data[index]&0xc0 == 0x80
}

func maximalInvalidSubpartLength(data []byte) int {
	lead := data[0]
	switch {
	case lead >= 0xc2 && lead <= 0xdf:
		return 1
	case lead >= 0xe0 && lead <= 0xef:
		if !secondByteFitsLead(lead, data) {
			return 1
		}
		return 2
	case lead >= 0xf0 && lead <= 0xf4:
		if !secondByteFitsLead(lead, data) {
			return 1
		}
		if !isContinuationByte(data, 2) {
			return 2
		}
		return 3
	default:
		return 1
	}
}

func secondByteFitsLead(lead byte, data []byte) bool {
	if len(data) < 2 {
		return false
	}
	second := data[1]
	switch lead {
	case 0xe0:
		return second >= 0xa0 && second <= 0xbf
	case 0xed:
		return second >= 0x80 && second <= 0x9f
	case 0xf0:
		return second >= 0x90 && second <= 0xbf
	case 0xf4:
		return second >= 0x80 && second <= 0x8f
	default:
		return second >= 0x80 && second <= 0xbf
	}
}
