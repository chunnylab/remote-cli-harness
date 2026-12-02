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

func TestRenderScreenTidiesDividersAndWrapsOnlyCodeOrBoxes(t *testing.T) {
	raw := strings.Join([]string{
		strings.Repeat("─", 80),
		"> สวัสดีครับ",
		"    fmt.Println(\"code\")",
		"    fmt.Println(\"more\")",
		"esc to cancel                    accept-edits · medium",
	}, "\n")

	_, htmlBody := renderScreen(raw, 3600)
	want := strings.Join([]string{
		"<blockquote>&gt; สวัสดีครับ</blockquote>",
		"<pre>    fmt.Println(\"code\")\n    fmt.Println(\"more\")</pre>",
		"esc to cancel  accept-edits · medium",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}

func TestRenderScreenKeepsCenteredBannersAndInlineBoxCharsAsProse(t *testing.T) {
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
		"<pre>│ col1 │ col2 │</pre>",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}

func TestRenderScreenUsesBlockquotesInlineCodeAndDiff(t *testing.T) {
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
		"<blockquote expandable>◦ Thought for 5s\n● Ran 2 commands\n• Edited <code>format.go</code></blockquote>",
		"แก้ไขไฟล์ <code>format.go</code> แล้ว",
		"<pre><code class=\"language-diff\">@@ -1,2 +1,2 @@\n    -old\n    +new</code></pre>",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}

func TestRenderScreenKeepsUnicodeTableInSinglePre(t *testing.T) {
	raw := strings.Join([]string{
		"  สรุปไฟล์หลัก:",
		"   ไฟล์       │ ขนาด   │ รายละเอียด",
		"  ────────────┼────────┼────────────",
		"   main.go    │ 19 KB  │ ซอร์สโค้ดหลัก",
	}, "\n")

	_, htmlBody := renderScreen(raw, 3600)
	want := strings.Join([]string{
		"  สรุปไฟล์หลัก:",
		"<pre>   ไฟล์       │ ขนาด   │ รายละเอียด\n  ────────────┼────────┼────────────\n   main.go    │ 19 KB  │ ซอร์สโค้ดหลัก</pre>",
	}, "\n")
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}

func TestRenderScreenKeepsBlockArtLogoInSinglePre(t *testing.T) {
	raw := strings.Join([]string{
		"      ▄▀▀▄        Antigravity CLI 1.5.22",
		"     ▀▀▀▀▀▀       user@example.com",
		"    ▀▀▀▀▀▀▀▀      Gemini 4 Hydrogen",
		"   ▄▀▀    ▀▀▄     ~",
		"  ▄▀▀      ▀▀▄",
	}, "\n")

	_, htmlBody := renderScreen(raw, 3600)
	want := "<pre>" + raw + "</pre>"
	if htmlBody != want {
		t.Fatalf("htmlBody =\n%s\nwant:\n%s", htmlBody, want)
	}
}
