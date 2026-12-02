package tmuxremote

import (
	"regexp"
	"strconv"
	"strings"
)

type textStyle struct {
	bold      bool
	italic    bool
	underline bool
	strike    bool
	link      string
}

type styledChar struct {
	r     rune
	style textStyle
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"{}|\\^` + "`" + `]+`)

// renderScreen converts raw tmux capture-pane output (including optional ANSI SGR
// and OSC 8 hyperlinks) into a plain-text snapshot for diffing and readable
// Telegram HTML: normal prose/status lines use native proportional text, long
// dividers and wide column gaps are tidied, and only code/box/table blocks
// are wrapped in <pre>.
func renderScreen(raw string, maxRunes int) (plain, htmlBody string) {
	lines := parseANSILines(raw)
	for i := range lines {
		line := lines[i]
		for len(line) > 0 && (line[len(line)-1].r == ' ' || line[len(line)-1].r == '\t') {
			line = line[:len(line)-1]
		}
		lines[i] = line
	}
	for len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && len(lines[0]) == 0 {
		lines = lines[1:]
	}
	if len(lines) == 0 {
		return "(empty screen)", "<i>(empty screen)</i>"
	}

	// Collapse 2+ consecutive blank lines into a single blank line.
	compacted := make([][]styledChar, 0, len(lines))
	prevBlank := false
	for _, line := range lines {
		if len(line) == 0 {
			if prevBlank {
				continue
			}
			prevBlank = true
		} else {
			prevBlank = false
		}
		compacted = append(compacted, line)
	}
	lines = compacted

	// Keep whole lines from the bottom within maxRunes.
	prefix := ""
	total := 0
	startIdx := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		lineLen := len(lines[i])
		if i < len(lines)-1 {
			lineLen++ // newline
		}
		if total+lineLen > maxRunes && startIdx < len(lines) {
			prefix = "(showing tail of screen)\n"
			break
		}
		total += lineLen
		startIdx = i
	}
	lines = lines[startIdx:]
	if len(lines) == 1 && len(lines[0]) > maxRunes {
		keep := max(0, maxRunes-40)
		lines[0] = lines[0][len(lines[0])-keep:]
		prefix = "(showing tail of screen)\n"
	}

	var pb strings.Builder
	pb.WriteString(prefix)
	for i, line := range lines {
		if i > 0 {
			pb.WriteByte('\n')
		}
		for _, ch := range line {
			pb.WriteRune(ch.r)
		}
	}
	plain = pb.String()

	kinds := classifyBlocks(lines)

	var hb strings.Builder
	if prefix != "" {
		hb.WriteString("<i>")
		hb.WriteString(Escape(strings.TrimSuffix(prefix, "\n")))
		hb.WriteString("</i>\n")
	}

	curKind := blockProse
	closeBlock := func(k blockKind) {
		switch k {
		case blockPre:
			hb.WriteString("</pre>")
		case blockDiff:
			hb.WriteString("</code></pre>")
		case blockPrompt, blockExpandable:
			hb.WriteString("</blockquote>")
		}
	}
	openBlock := func(k blockKind) {
		switch k {
		case blockPre:
			hb.WriteString("<pre>")
		case blockDiff:
			hb.WriteString(`<pre><code class="language-diff">`)
		case blockPrompt:
			hb.WriteString("<blockquote>")
		case blockExpandable:
			hb.WriteString("<blockquote expandable>")
		}
	}

	wroteAny := false
	for i, line := range lines {
		k := kinds[i]
		if k == blockSkip {
			continue
		}
		if k != curKind {
			closeBlock(curKind)
		}
		if wroteAny {
			hb.WriteByte('\n')
		}
		if k != curKind {
			openBlock(k)
			curKind = k
		}
		wroteAny = true
		if k != blockPre && k != blockDiff {
			line = tidyProseLine(line)
		}
		renderStyledLine(&hb, line, k != blockPre && k != blockDiff)
	}
	closeBlock(curKind)
	return plain, hb.String()
}

type blockKind int

const (
	blockProse blockKind = iota
	blockPre
	blockDiff
	blockPrompt
	blockExpandable
	blockSkip
)

func classifyBlocks(lines [][]styledChar) []blockKind {
	preFlags := classifyPreLines(lines)
	kinds := make([]blockKind, len(lines))
	isLog := make([]bool, len(lines))

	for i, line := range lines {
		if preFlags[i] {
			kinds[i] = blockPre
			continue
		}
		s := linePlainString(line)
		trimmed := strings.TrimSpace(s)
		if isPromptLine(trimmed) {
			kinds[i] = blockPrompt
			continue
		}
		if isLogLine(trimmed) {
			isLog[i] = true
		}
	}

	// Mark diff <pre> runs with blockDiff.
	for i := 0; i < len(lines); {
		if kinds[i] != blockPre {
			i++
			continue
		}
		j := i
		hasDiff := false
		for j < len(lines) && kinds[j] == blockPre {
			trimmed := strings.TrimSpace(linePlainString(lines[j]))
			if strings.HasPrefix(trimmed, "@@ ") || strings.HasPrefix(trimmed, "+++ ") || strings.HasPrefix(trimmed, "--- ") || strings.HasPrefix(trimmed, "diff --git ") {
				hasDiff = true
			}
			j++
		}
		if hasDiff {
			for k := i; k < j; k++ {
				kinds[k] = blockDiff
			}
		}
		i = j
	}

	// Collapse 3+ consecutive thought/tool log lines into <blockquote expandable>.
	for i := 0; i < len(lines); {
		if !isLog[i] {
			i++
			continue
		}
		j := i
		count := 0
		for j < len(lines) && (isLog[j] || (len(lines[j]) == 0 && j+1 < len(lines) && isLog[j+1])) {
			if isLog[j] {
				count++
			}
			j++
		}
		if count >= 3 {
			for k := i; k < j; k++ {
				kinds[k] = blockExpandable
			}
		}
		i = j
	}

	// Omit redundant standalone divider lines immediately wrapping a <blockquote> prompt.
	for i, line := range lines {
		if kinds[i] != blockProse {
			continue
		}
		if _, ok := dividerRune(line); !ok {
			continue
		}
		if (i > 0 && kinds[i-1] == blockPrompt) || (i+1 < len(lines) && kinds[i+1] == blockPrompt) {
			kinds[i] = blockSkip
		}
	}

	return kinds
}

func linePlainString(line []styledChar) string {
	var b strings.Builder
	for _, ch := range line {
		b.WriteRune(ch.r)
	}
	return b.String()
}

func isPromptLine(trimmed string) bool {
	return trimmed == ">" || trimmed == "❯" || strings.HasPrefix(trimmed, "> ") || strings.HasPrefix(trimmed, "❯ ")
}

func isLogLine(trimmed string) bool {
	if strings.HasPrefix(trimmed, "... ") && strings.Contains(trimmed, "more action") {
		return true
	}
	for _, b := range []string{"◦ ", "▸ ", "• ", "● "} {
		if rest, ok := strings.CutPrefix(trimmed, b); ok {
			for _, p := range []string{
				"Thought", "Ran ", "Explored ", "Edited ", "Read ",
				"Created ", "Updated ", "Deleted ", "Searched ",
				"Bash(", "Read(", "Edit(", "Write(",
			} {
				if strings.HasPrefix(rest, p) {
					return true
				}
			}
			return false
		}
	}
	return false
}

func classifyPreLines(lines [][]styledChar) []bool {
	flags := make([]bool, len(lines))
	deepIndent := make([]bool, len(lines))
	for i, line := range lines {
		flags[i], deepIndent[i] = isPreLine(line)
	}
	// Promote deeply indented lines (>=9 spaces) only when adjacent to a <pre> block;
	// isolated deeply indented lines are centered UI text (e.g. compaction banners).
	for pass := 0; pass < 2; pass++ {
		for i := range lines {
			if !deepIndent[i] || flags[i] {
				continue
			}
			if (i > 0 && flags[i-1]) || (i+1 < len(lines) && flags[i+1]) {
				flags[i] = true
			}
		}
	}
	// Keep single blank lines inside a <pre> block when both neighbors are <pre>.
	for i := 1; i < len(lines)-1; i++ {
		if len(lines[i]) == 0 && flags[i-1] && flags[i+1] {
			flags[i] = true
		}
	}
	return flags
}

func isPreLine(line []styledChar) (isPre bool, isDeepIndent bool) {
	if len(line) == 0 {
		return false, false
	}
	leadingSpaces := 0
	hasTab := false
	for _, ch := range line {
		if ch.r == '\t' {
			hasTab = true
			break
		}
		if ch.r == ' ' {
			leadingSpaces++
			continue
		}
		break
	}

	var raw strings.Builder
	for _, ch := range line {
		raw.WriteRune(ch.r)
	}
	trimmed := strings.TrimSpace(raw.String())
	if trimmed == "" {
		return false, false
	}

	if isTableOrBoxLine(trimmed) || hasBlockArt(trimmed) {
		return true, false
	}
	if strings.HasPrefix(trimmed, "@@ ") || strings.HasPrefix(trimmed, "+++ ") || strings.HasPrefix(trimmed, "--- ") {
		return true, false
	}
	if isBulletLine(trimmed) {
		return false, false
	}
	if hasTab || (leadingSpaces >= 4 && leadingSpaces <= 8) {
		return true, false
	}
	if leadingSpaces >= 9 {
		return false, true
	}
	return false, false
}

func isBulletLine(trimmed string) bool {
	for _, p := range []string{"• ", "◦ ", "▸ ", "- ", "* ", "+ "} {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return false
}

func isTableOrBoxLine(trimmed string) bool {
	const boxRunes = "│┌┐└┘├┤┬┴┼╭╮╰╯╔╗╚╝╠╣╦╩╬║"
	for _, r := range trimmed {
		if strings.ContainsRune(boxRunes, r) {
			return true
		}
		break
	}
	if strings.Contains(trimmed, " │ ") || strings.ContainsRune(trimmed, '┼') || strings.ContainsRune(trimmed, '╬') {
		return true
	}
	return strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") && strings.Count(trimmed, "|") >= 2
}

func hasBlockArt(trimmed string) bool {
	for _, r := range trimmed {
		if r >= 0x2580 && r <= 0x259F {
			return true
		}
	}
	return false
}

// tidyProseLine shortens wide terminal dividers (standalone or inline), trims
// centered-banner leading padding, and collapses huge internal column-padding
// gaps to two spaces.
func tidyProseLine(line []styledChar) []styledChar {
	if len(line) == 0 {
		return line
	}
	if divChar, ok := dividerRune(line); ok && len(line) > 12 {
		st := line[0].style
		out := make([]styledChar, 12)
		for i := range out {
			out[i] = styledChar{r: divChar, style: st}
		}
		return out
	}

	// Trim leading padding of 4+ spaces on non-<pre> lines (e.g. centered banners).
	leadingSpaces := 0
	for leadingSpaces < len(line) && line[leadingSpaces].r == ' ' {
		leadingSpaces++
	}
	if leadingSpaces >= 4 {
		line = line[leadingSpaces:]
	}

	// Shorten inline horizontal divider runs (6+ of ─/━/═) to 4 chars, and
	// collapse internal runs of 4+ spaces into 2 spaces.
	out := make([]styledChar, 0, len(line))
	seenNonSpace := false
	for i := 0; i < len(line); {
		r := line[i].r
		if r == ' ' {
			j := i + 1
			for j < len(line) && line[j].r == ' ' {
				j++
			}
			if seenNonSpace && j-i >= 4 {
				out = append(out, line[i], line[i+1])
			} else {
				out = append(out, line[i:j]...)
			}
			i = j
			continue
		}
		seenNonSpace = true
		if strings.ContainsRune("─━═", r) {
			j := i + 1
			for j < len(line) && line[j].r == r {
				j++
			}
			if j-i >= 6 {
				out = append(out, line[i:i+4]...)
			} else {
				out = append(out, line[i:j]...)
			}
			i = j
			continue
		}
		out = append(out, line[i])
		i++
	}
	return out
}

func dividerRune(line []styledChar) (rune, bool) {
	var char rune
	count := 0
	for _, ch := range line {
		if ch.r == ' ' {
			continue
		}
		if !strings.ContainsRune("─━═-=_", ch.r) {
			return 0, false
		}
		if char == 0 {
			char = ch.r
		} else if ch.r != char {
			return 0, false
		}
		count++
	}
	return char, count >= 8
}

func renderStyledLine(hb *strings.Builder, line []styledChar, inlineCode bool) {
	var active textStyle
	closeTags := func() {
		if active.link != "" {
			hb.WriteString("</a>")
		}
		if active.strike {
			hb.WriteString("</s>")
		}
		if active.underline {
			hb.WriteString("</u>")
		}
		if active.italic {
			hb.WriteString("</i>")
		}
		if active.bold {
			hb.WriteString("</b>")
		}
		active = textStyle{}
	}
	openTags := func(st textStyle) {
		if st.bold {
			hb.WriteString("<b>")
		}
		if st.italic {
			hb.WriteString("<i>")
		}
		if st.underline {
			hb.WriteString("<u>")
		}
		if st.strike {
			hb.WriteString("<s>")
		}
		if st.link != "" {
			hb.WriteString(`<a href="`)
			hb.WriteString(escapeAttr(st.link))
			hb.WriteString(`">`)
		}
		active = st
	}

	for i := 0; i < len(line); {
		st := line[i].style
		if st != active {
			closeTags()
			openTags(st)
		}
		j := i + 1
		for j < len(line) && line[j].style == st {
			j++
		}
		var seg strings.Builder
		for k := i; k < j; k++ {
			seg.WriteRune(line[k].r)
		}
		if st.link != "" {
			hb.WriteString(Escape(seg.String()))
		} else if inlineCode && st == (textStyle{}) {
			hb.WriteString(renderProseSegment(seg.String()))
		} else {
			hb.WriteString(linkifyHTML(seg.String()))
		}
		i = j
	}
	closeTags()
}

var inlineCodeRe = regexp.MustCompile("`([^`\n]+)`")

func renderProseSegment(s string) string {
	matches := inlineCodeRe.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return linkifyHTML(s)
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(linkifyHTML(s[last:m[0]]))
		b.WriteString("<code>")
		b.WriteString(Escape(s[m[2]:m[3]]))
		b.WriteString("</code>")
		last = m[1]
	}
	b.WriteString(linkifyHTML(s[last:]))
	return b.String()
}

func escapeAttr(s string) string {
	return strings.ReplaceAll(Escape(s), `"`, "&quot;")
}

func linkifyHTML(s string) string {
	matches := urlRe.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return Escape(s)
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		rawURL := trimURLTrailing(s[start:end])
		end = start + len(rawURL)
		b.WriteString(Escape(s[last:start]))
		b.WriteString(`<a href="`)
		b.WriteString(escapeAttr(rawURL))
		b.WriteString(`">`)
		b.WriteString(Escape(rawURL))
		b.WriteString("</a>")
		last = end
	}
	b.WriteString(Escape(s[last:]))
	return b.String()
}

func trimURLTrailing(u string) string {
	for len(u) > 0 {
		last := u[len(u)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			u = u[:len(u)-1]
		case ')':
			if strings.Count(u, "(") < strings.Count(u, ")") {
				u = u[:len(u)-1]
			} else {
				return u
			}
		case ']':
			if strings.Count(u, "[") < strings.Count(u, "]") {
				u = u[:len(u)-1]
			} else {
				return u
			}
		default:
			return u
		}
	}
	return u
}

func parseANSILines(raw string) [][]styledChar {
	raw = strings.TrimSuffix(raw, "\n")
	var lines [][]styledChar
	var cur []styledChar
	var st textStyle

	for i := 0; i < len(raw); {
		if raw[i] == '\x1b' && i+1 < len(raw) {
			switch raw[i+1] {
			case '[':
				end := i + 2
				for end < len(raw) && (raw[end] < 0x40 || raw[end] > 0x7e) {
					end++
				}
				if end < len(raw) {
					if raw[end] == 'm' {
						applySGR(&st, raw[i+2:end])
					}
					i = end + 1
					continue
				}
			case ']':
				// OSC sequence terminated by BEL (\x07) or ST (\x1b\\).
				end := i + 2
				termLen := 0
				for end < len(raw) {
					if raw[end] == '\x07' {
						termLen = 1
						break
					}
					if raw[end] == '\x1b' && end+1 < len(raw) && raw[end+1] == '\\' {
						termLen = 2
						break
					}
					end++
				}
				if termLen > 0 {
					applyOSC(&st, raw[i+2:end])
					i = end + termLen
					continue
				}
			default:
				i += 2
				continue
			}
		}
		if raw[i] == '\r' {
			i++
			continue
		}
		if raw[i] == '\n' {
			lines = append(lines, cur)
			cur = nil
			i++
			continue
		}
		r, size := decodeRune(raw[i:])
		cur = append(cur, styledChar{r: r, style: st})
		i += size
	}
	lines = append(lines, cur)
	return lines
}

func decodeRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 1
}

func applySGR(st *textStyle, params string) {
	if params == "" {
		*st = textStyle{link: st.link}
		return
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		code, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		switch code {
		case 0:
			*st = textStyle{link: st.link}
		case 1:
			st.bold = true
		case 3:
			st.italic = true
		case 4:
			st.underline = true
		case 9:
			st.strike = true
		case 22:
			st.bold = false
		case 23:
			st.italic = false
		case 24:
			st.underline = false
		case 29:
			st.strike = false
		case 38, 48:
			// Extended color: 38;5;N or 38;2;R;G;B. Skip sub-parameters.
			if i+1 < len(parts) {
				switch parts[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
		}
	}
}

func applyOSC(st *textStyle, body string) {
	// OSC 8 hyperlink: 8;params;uri
	if !strings.HasPrefix(body, "8;") {
		return
	}
	rest := strings.TrimPrefix(body, "8;")
	_, uri, ok := strings.Cut(rest, ";")
	if !ok {
		return
	}
	if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
		st.link = uri
	} else {
		st.link = ""
	}
}
