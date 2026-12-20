package gitprotocol

import "testing"

func TestDecodeUTF8LossilyReplacesMaximalSubparts(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"Hello \xF0\x90\x80World", "Hello �World"},
		{"Caf\xe9\n", "Caf�\n"},
		{"\xe0\x80", "��"},
		{"\xed\xa0\x80", "���"},
		{"\xe2\x82", "�"},
		{"\xe2\x82A", "�A"},
		{"\xc3", "�"},
		{"\xc3(", "�("},
		{"\xf4\x90\x80\x80", "����"},
		{"\xff\xfe", "��"},
		{"valid � stays", "valid � stays"},
	} {
		if got := DecodeUTF8Lossily([]byte(tc.input)); got != tc.want {
			t.Errorf("DecodeUTF8Lossily(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
