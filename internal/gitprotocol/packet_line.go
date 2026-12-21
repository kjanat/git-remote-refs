package gitprotocol

import (
	"bytes"
	"fmt"
)

// Git's pkt-line format caps a packet at 65520 bytes including its 4-byte length (gitprotocol-common(5)).
const maximumPacketLength = 65520

type packetKind uint8

const (
	packetKindFlush packetKind = iota
	packetKindDelimiter
	packetKindResponseEnd
	packetKindData
)

type packet struct {
	kind    packetKind
	payload []byte
}

type packetReader struct {
	input []byte
}

func newPacketReader(input []byte) *packetReader { return &packetReader{input: input} }

func (reader *packetReader) isEmpty() bool { return len(reader.input) == 0 }

func (reader *packetReader) peek() (packet, error) {
	lookahead := packetReader{input: reader.input}
	return lookahead.read()
}

func (reader *packetReader) read() (packet, error) {
	if len(reader.input) < 4 {
		return packet{}, protocolViolation("truncated packet header")
	}
	size := 0
	for _, digit := range reader.input[:4] {
		value, ok := hexDigitValue(digit)
		if !ok {
			return packet{}, protocolViolation("invalid packet length")
		}
		size = size*16 + int(value)
	}
	var next packet
	consumed := 4
	switch {
	case size == 0:
		next = packet{kind: packetKindFlush}
	case size == 1:
		next = packet{kind: packetKindDelimiter}
	case size == 2:
		next = packet{kind: packetKindResponseEnd}
	case size >= 4 && size <= maximumPacketLength:
		if len(reader.input) < size {
			return packet{}, protocolViolation("truncated packet")
		}
		next = packet{kind: packetKindData, payload: reader.input[4:size]}
		consumed = size
	default:
		return packet{}, protocolViolation("invalid packet length")
	}
	reader.input = reader.input[consumed:]
	return next, nil
}

func (reader *packetReader) line() ([]byte, bool, error) {
	next, err := reader.read()
	if err != nil {
		return nil, false, err
	}
	switch next.kind {
	case packetKindData:
		return trimPacketNewline(next.payload), true, nil
	case packetKindFlush:
		return nil, false, nil
	default:
		return nil, false, protocolViolation("unexpected packet")
	}
}

func trimPacketNewline(data []byte) []byte {
	trimmed, _ := bytes.CutSuffix(data, []byte("\n"))
	return trimmed
}

type packetWriter struct {
	output []byte
}

func (writer *packetWriter) line(line string) error {
	size := len(line) + 5
	if size > maximumPacketLength {
		return limitExceeded("packet length")
	}
	writer.output = fmt.Appendf(writer.output, "%04x%s\n", size, line)
	return nil
}

func (writer *packetWriter) delimiter() { writer.output = append(writer.output, "0001"...) }

func (writer *packetWriter) flush() { writer.output = append(writer.output, "0000"...) }

func (writer *packetWriter) finish() []byte { return writer.output }
