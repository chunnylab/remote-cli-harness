package tmuxremote

import (
	"strings"
	"testing"
)

func TestRenderScreenFormatsANSIAndURLs(t *testing.T) {
	raw := "\x1b[1;32mBuild OK\x1b[0m\n" +
		"Open https://example.com/docs?a=1&b=2.   \n" +
		"\x1b]8;;https://github.com/chunnylab\x07Repo\x1b]8;;\x07 and \x1b[4munder\x1b[24m\n\n"

	plain, htmlBody := renderScreen(raw, 3600)
	wantPlain := "Build OK\nOpen https://example.com/docs?a=1&b=2.\nRepo and under"
	if plain != wantPlain {
		t.Fatalf("plain = %q, want %q", plain, wantPlain)
	}

	for _, want := range []string{
		"<b>Build OK</b>",
		`<a href="https://example.com/docs?a=1&amp;b=2">https://example.com/docs?a=1&amp;b=2</a>.`,
		`<a href="https://github.com/chunnylab">Repo</a>`,
		"<u>under</u>",
	} {
		if !strings.Contains(htmlBody, want) {
			t.Fatalf("missing %q in:\n%s", want, htmlBody)
		}
	}
	if !strings.HasPrefix(htmlBody, "<pre>") || !strings.HasSuffix(htmlBody, "</pre>") {
		t.Fatalf("must be wrapped in <pre>: %s", htmlBody)
	}
}
