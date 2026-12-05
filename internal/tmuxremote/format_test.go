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
	if strings.Contains(htmlBody, "<pre>") {
		t.Fatalf("normal prose should not be wrapped in <pre>:\n%s", htmlBody)
	}
}

func TestRenderScreenTidiesDividersAndAvoidsCallouts(t *testing.T) {
	raw := strings.Join([]string{
		strings.Repeat("─", 80),
		"> สวัสดีครับ",
		"    fmt.Println(\"code\")",
		"    fmt.Println(\"more\")",
		"esc to cancel                    accept-edits · medium",
	}, "\n")

	_, htmlBody := renderScreen(raw, 3600)
	want := strings.Join([]string{
		"────────────",
		"&gt; สวัสดีครับ",
		"fmt.Println(\"code\")",
		"fmt.Println(\"more\")",
		"esc to cancel  accept-edits · medium",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}

func TestRenderScreenKeepsCenteredBannersAndBoxCharsWithoutPre(t *testing.T) {
	raw := strings.Join([]string{
		strings.Repeat("─", 40) + " Conversation compacted " + strings.Repeat("─", 40),
		"                350 steps summarized · took 22s",
		"  หรือกรอบ box-drawing แนวตั้ง (│, ┌, ╭ ฯลฯ) ยังเป็นข้อความปกติ",
		"│ col1 │ col2 │",
	}, "\n")

	_, htmlBody := renderScreen(raw, 3600)
	want := strings.Join([]string{
		"──── Conversation compacted ────",
		"350 steps summarized · took 22s",
		"  หรือกรอบ box-drawing แนวตั้ง (│, ┌, ╭ ฯลฯ) ยังเป็นข้อความปกติ",
		"│ col1 │ col2 │",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}

func TestRenderScreenPreservesInlineCodeWithoutBlockquotesOrPre(t *testing.T) {
	raw := strings.Join([]string{
		"◦ Thought for 5s",
		"● Ran 2 commands",
		"• Edited `format.go`",
		"แก้ไขไฟล์ `format.go` แล้ว",
		"@@ -1,2 +1,2 @@",
		"    -old",
		"    +new",
	}, "\n")

	_, htmlBody := renderScreen(raw, 3600)
	want := strings.Join([]string{
		"◦ Thought for 5s",
		"● Ran 2 commands",
		"• Edited <code>format.go</code>",
		"แก้ไขไฟล์ <code>format.go</code> แล้ว",
		"@@ -1,2 +1,2 @@",
		"-old",
		"+new",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
	if strings.Contains(htmlBody, "<pre") || strings.Contains(htmlBody, "<blockquote") {
		t.Fatalf("output must not contain <pre> or <blockquote>:\n%s", htmlBody)
	}
}
