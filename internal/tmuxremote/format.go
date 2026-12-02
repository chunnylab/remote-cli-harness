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
// and OSC 8 hyperlinks) into a plain-text snapshot for diffing and a Telegram-safe
// <pre> HTML block with bold, italic, underline, strikethrough, and clickable URLs.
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

	var all []styledChar
	for i, line := range lines {
		if i > 0 {
			all = append(all, styledChar{r: '\n'})
		}
		all = append(all, line...)
	}
	if len(all) == 0 {
		return "(empty screen)", "<pre>(empty screen)</pre>"
	}

	prefix := ""
	if len(all) > maxRunes {
		keep := max(0, maxRunes-40)
		all = all[len(all)-keep:]
		prefix = "(showing tail of screen)\n"
	}

	var pb strings.Builder
	pb.WriteString(prefix)
	for _, ch := range all {
		pb.WriteRune(ch.r)
	}
	plain = pb.String()

	var hb strings.Builder
	hb.WriteString("<pre>")
	hb.WriteString(Escape(prefix))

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

	for i := 0; i < len(all); {
		st := all[i].style
		if st != active {
			closeTags()
			openTags(st)
		}
		j := i + 1
		for j < len(all) && all[j].style == st {
			j++
		}
		var seg strings.Builder
		for k := i; k < j; k++ {
			seg.WriteRune(all[k].r)
		}
		if st.link != "" {
			hb.WriteString(Escape(seg.String()))
		} else {
			hb.WriteString(linkifyHTML(seg.String()))
		}
		i = j
	}
	closeTags()
	hb.WriteString("</pre>")
	return plain, hb.String()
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
