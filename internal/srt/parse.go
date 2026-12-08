package srt

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Block holds the original lines and an optional replacement for its text.
type Block struct {
	IndexLine   string
	Timing      string
	Text        []string
	Raw         string
	Valid       bool
	Translation *string
}

// Parse normalizes the file before separating subtitle blocks.
func Parse(data []byte) ([]Block, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("input is not valid UTF-8")
	}
	source := strings.TrimPrefix(string(data), "\ufeff")
	source = strings.ReplaceAll(source, "\r\n", "\n")

	var blocks []Block
	var lines []string
	flush := func() {
		if len(lines) == 0 {
			return
		}
		block := Block{Raw: strings.Join(lines, "\n")}
		if len(lines) >= 3 && isIndex(lines[0]) &&
			(strings.Contains(lines[1], "-->") || strings.Contains(lines[1], "–>")) {
			block.IndexLine = lines[0]
			block.Timing = lines[1]
			block.Text = lines[2:]
			block.Valid = true
		}
		blocks = append(blocks, block)
		lines = nil
	}
	for _, line := range strings.Split(source, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
		} else {
			lines = append(lines, line)
		}
	}
	flush()
	return blocks, nil
}

func isIndex(line string) bool {
	index := strings.TrimSpace(line)
	if index == "" {
		return false
	}
	for _, digit := range index {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// Write joins the blocks using a single blank line between them.
func Write(blocks []Block) []byte {
	var output strings.Builder
	for pos, block := range blocks {
		if pos > 0 {
			output.WriteString("\n\n")
		}
		if !block.Valid || block.Translation == nil {
			output.WriteString(block.Raw)
			continue
		}
		output.WriteString(block.IndexLine)
		output.WriteByte('\n')
		output.WriteString(block.Timing)
		output.WriteByte('\n')
		output.WriteString(*block.Translation)
	}
	return []byte(output.String())
}
