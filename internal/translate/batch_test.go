package translate

import (
	"slices"
	"testing"
)

func TestParseMarkedResponse(t *testing.T) {
	got, err := ParseMarkedResponse(" [[1]] <i>اول</i>\r\n[[2]] دوم\n", 2)
	if err != nil || !slices.Equal(got, []string{"<i>اول</i>", "دوم"}) {
		t.Fatalf("parsed %q, error %v", got, err)
	}
	for name, content := range map[string]string{
		"missing":    "[[1]] one",
		"duplicate":  "[[1]] one\n[[1]] two",
		"reordered":  "[[2]] two\n[[1]] one",
		"unmarked":   "one\n[[2]] two",
		"preamble":   "Translation:\n[[1]] one\n[[2]] two",
		"empty text": "[[1]] one\n[[2]] ",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := ParseMarkedResponse(content, 2); err == nil {
				t.Fatalf("accepted malformed output: %q", got)
			}
		})
	}
}
