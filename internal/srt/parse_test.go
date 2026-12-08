package srt

import (
	"bytes"
	"testing"
)

func TestParseWrite(t *testing.T) {
	const canonical = " 009 \n 00:00:01,000 --> 00:00:02,000 \n<i>hello</i>\nworld\n\n2\n00:00:03,000 --> 00:00:04,000\nbye"
	cases := []struct {
		name, input, want string
	}{
		{"byte-identical without final newline", canonical, canonical},
		{"normalize CRLF and BOM", "\ufeff 009 \r\n 00:00:01,000 --> 00:00:02,000 \r\n<i>hello</i>\r\nworld\r\n\r\n2\r\n00:00:03,000 --> 00:00:04,000\r\nbye", canonical},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			blocks, err := Parse([]byte(test.input))
			if err != nil {
				t.Fatal(err)
			}
			if len(blocks) != 2 || !blocks[0].Valid || len(blocks[0].Text) != 2 {
				t.Fatalf("unexpected blocks: %#v", blocks)
			}
			if got := Write(blocks); !bytes.Equal(got, []byte(test.want)) {
				t.Fatalf("output = %q, want %q", got, test.want)
			}
		})
	}
}

func TestWriteKeepsMalformedBlocksAndHeaders(t *testing.T) {
	const header = " 0007 \n00:00:03,000 --> 00:00:04,000 X1:2 "
	const malformed = "not an index\n00:00:05,000 --> 00:00:06,000\nuntouched "
	blocks, err := Parse([]byte("\n\n" + header + "\nold text\n \t\n\n" + malformed + "\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 || blocks[1].Valid {
		t.Fatalf("unexpected blocks: %#v", blocks)
	}
	text := "ترجمه"
	blocks[0].Translation = &text
	if got, want := string(Write(blocks)), header+"\n"+text+"\n\n"+malformed; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
