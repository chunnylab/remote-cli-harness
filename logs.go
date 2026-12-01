package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	thoughtLogRe         = regexp.MustCompile(`(?s)\[THOUGHT_LOG\]\s*(.*?)\s*\[/THOUGHT_LOG\]`)
	thoughtLogUnclosedRe = regexp.MustCompile(`(?s)\[THOUGHT_LOG\]\s*(.*)$`)
)

type DecisionEntry struct {
	Timestamp         string   `json:"timestamp"`
	Kind              string   `json:"kind"` // chat, brief, urgent, approval
	Prompt            string   `json:"prompt"`
	ThoughtLog        string   `json:"thought_log,omitempty"`
	InternalReasoning []string `json:"internal_reasoning,omitempty"`
	MCPCalls          []string `json:"mcp_calls,omitempty"`
	ApprovalAction    string   `json:"approval_action,omitempty"`
	Reply             string   `json:"reply,omitempty"`
	Error             string   `json:"error,omitempty"`
}

type decisionLogger struct {
	mu          sync.Mutex
	dir         string
	stateDBPath string
}

func newDecisionLogger(dir, stateDBPath string) *decisionLogger {
	if dir != "" {
		_ = os.MkdirAll(dir, 0700)
	}
	return &decisionLogger{dir: dir, stateDBPath: stateDBPath}
}

func extractThoughtLog(reply string) (cleanReply, thought string) {
	if matches := thoughtLogRe.FindAllStringSubmatch(reply, -1); len(matches) > 0 {
		var parts []string
		for _, m := range matches {
			if t := strings.TrimSpace(m[1]); t != "" {
				parts = append(parts, t)
			}
		}
		thought = strings.Join(parts, "\n")
		cleanReply = strings.TrimSpace(thoughtLogRe.ReplaceAllString(reply, ""))
		return cleanReply, thought
	}
	if m := thoughtLogUnclosedRe.FindStringSubmatch(reply); len(m) == 2 {
		thought = strings.TrimSpace(m[1])
		cleanReply = strings.TrimSpace(thoughtLogUnclosedRe.ReplaceAllString(reply, ""))
		return cleanReply, thought
	}
	return strings.TrimSpace(reply), ""
}

func (l *decisionLogger) jsonlPath() string {
	return filepath.Join(l.dir, "decisions.jsonl")
}

func (l *decisionLogger) dailyLogPath(t time.Time) string {
	return filepath.Join(l.dir, t.Format("2006-01-02")+".log")
}

func (l *decisionLogger) record(now time.Time, entry DecisionEntry) error {
	if l == nil || l.dir == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := os.MkdirAll(l.dir, 0700); err != nil {
		return err
	}
	if entry.Timestamp == "" {
		entry.Timestamp = now.Format("2006-01-02 15:04:05")
	}

	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if err := appendFile(l.jsonlPath(), append(b, '\n')); err != nil {
		return err
	}
	return appendFile(l.dailyLogPath(now), []byte(formatDailyLogEntry(entry)))
}

func appendFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

func formatDailyLogEntry(e DecisionEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== [%s] (%s) ===\n", e.Timestamp, e.Kind)
	fmt.Fprintf(&b, "Prompt: %s\n", oneLine(e.Prompt, 300))
	if e.ThoughtLog != "" {
		fmt.Fprintf(&b, "Thought & Decision (GLM):\n%s\n", e.ThoughtLog)
	}
	if len(e.InternalReasoning) > 0 {
		fmt.Fprintf(&b, "Internal Reasoning:\n- %s\n", strings.Join(e.InternalReasoning, "\n- "))
	}
	if len(e.MCPCalls) > 0 {
		fmt.Fprintf(&b, "MCP Calls:\n- %s\n", strings.Join(e.MCPCalls, "\n- "))
	}
	if e.ApprovalAction != "" {
		fmt.Fprintf(&b, "Approval Requested: %s\n", e.ApprovalAction)
	}
	if e.Error != "" {
		fmt.Fprintf(&b, "Error: %s\n", e.Error)
	} else if e.Reply != "" {
		fmt.Fprintf(&b, "Reply: %s\n", oneLine(e.Reply, 400))
	}
	b.WriteString("\n")
	return b.String()
}

func (l *decisionLogger) readAll() ([]DecisionEntry, error) {
	if l == nil || l.dir == "" {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	f, err := os.Open(l.jsonlPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var entries []DecisionEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e DecisionEntry
		if err := json.Unmarshal([]byte(line), &e); err == nil {
			entries = append(entries, e)
		}
	}
	return entries, sc.Err()
}

// queryLogs handles "/logs", "/logs <n>", "/logs today", "/logs YYYY-MM-DD", and "/logs search <kw>".
func (l *decisionLogger) queryLogs(arg string, now time.Time) string {
	entries, err := l.readAll()
	if err != nil {
		return "อ่านไฟล์ log ไม่สำเร็จ: " + err.Error()
	}
	if len(entries) == 0 {
		return "ยังไม่มีบันทึกวิธีคิดในระบบ (" + l.jsonlPath() + ")"
	}

	arg = strings.TrimSpace(arg)
	var matched []DecisionEntry
	title := ""

	switch {
	case arg == "" || isPositiveInt(arg):
		limit := 3
		if n, err := strconv.Atoi(arg); err == nil && n > 0 {
			limit = n
		}
		if limit > 10 {
			limit = 10
		}
		if len(entries) > limit {
			matched = entries[len(entries)-limit:]
		} else {
			matched = entries
		}
		title = fmt.Sprintf("บันทึกวิธีคิดและวิธีจัดการล่าสุด %d รายการ (ทั้งหมด %d)", len(matched), len(entries))

	case arg == "today" || isDateYYYYMMDD(arg):
		datePrefix := arg
		if arg == "today" {
			datePrefix = now.Format("2006-01-02")
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Timestamp, datePrefix) {
				matched = append(matched, e)
			}
		}
		if len(matched) == 0 {
			return fmt.Sprintf("ไม่พบบันทึกของวันที่ %s", datePrefix)
		}
		totalDay := len(matched)
		if len(matched) > 10 {
			matched = matched[len(matched)-10:]
		}
		title = fmt.Sprintf("บันทึกวันที่ %s (แสดง %d จาก %d รายการ)\nไฟล์: %s", datePrefix, len(matched), totalDay, filepath.Join(l.dir, datePrefix+".log"))

	case strings.HasPrefix(arg, "search "):
		kw := strings.TrimSpace(strings.TrimPrefix(arg, "search "))
		if kw == "" {
			return "ระบุคำค้น เช่น /logs search archive"
		}
		kwLow := strings.ToLower(kw)
		for _, e := range entries {
			if entryContains(e, kwLow) {
				matched = append(matched, e)
			}
		}
		if len(matched) == 0 {
			return fmt.Sprintf("ไม่พบบันทึกที่ตรงกับคำค้น %q", kw)
		}
		totalMatch := len(matched)
		if len(matched) > 5 {
			matched = matched[len(matched)-5:]
		}
		title = fmt.Sprintf("ผลค้นหา %q (แสดง %d จาก %d รายการ)", kw, len(matched), totalMatch)

	default:
		return "รูปแบบคำสั่ง /logs:\n- /logs หรือ /logs 5 (ดูรายการล่าสุด)\n- /logs today หรือ /logs YYYY-MM-DD (ดูตามวันที่)\n- /logs search <คำค้น> (ค้นหาวิธีคิด/การจัดการ)"
	}

	var b strings.Builder
	b.WriteString(title + "\n")
	for i, e := range matched {
		b.WriteString("\n" + formatTelegramLogEntry(i+1, e))
	}
	return strings.TrimSpace(b.String())
}

func formatTelegramLogEntry(idx int, e DecisionEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d) [%s] (%s)\n", idx, e.Timestamp, e.Kind)
	fmt.Fprintf(&b, "• คำสั่ง: %s\n", oneLine(e.Prompt, 160))
	if e.ThoughtLog != "" {
		fmt.Fprintf(&b, "• บันทึก GLM:\n%s\n", e.ThoughtLog)
	}
	if len(e.InternalReasoning) > 0 {
		fmt.Fprintf(&b, "• Reasoning ภายใน: %s\n", oneLine(strings.Join(e.InternalReasoning, " | "), 280))
	}
	if len(e.MCPCalls) > 0 {
		fmt.Fprintf(&b, "• MCP ที่เรียก: %s\n", strings.Join(e.MCPCalls, ", "))
	}
	if e.ApprovalAction != "" {
		fmt.Fprintf(&b, "• ขออนุมัติ: %s\n", e.ApprovalAction)
	}
	if e.Error != "" {
		fmt.Fprintf(&b, "• ข้อผิดพลาด: %s\n", e.Error)
	} else if e.ThoughtLog == "" && e.Reply != "" {
		fmt.Fprintf(&b, "• คำตอบ: %s\n", oneLine(e.Reply, 200))
	}
	return strings.TrimRight(b.String(), "\n")
}

func entryContains(e DecisionEntry, kwLow string) bool {
	fields := []string{
		e.Timestamp, e.Kind, e.Prompt, e.ThoughtLog,
		strings.Join(e.InternalReasoning, " "),
		strings.Join(e.MCPCalls, " "),
		e.ApprovalAction, e.Reply, e.Error,
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), kwLow) {
			return true
		}
	}
	return false
}

func isPositiveInt(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0
}

func isDateYYYYMMDD(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func oneLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "..."
	}
	return s
}

// extractHermesTrace reads internal reasoning and MCP tool calls from Hermes state.db
// for messages created at or after sinceUnix. Best-effort: returns nil on any error.
func extractHermesTrace(ctx context.Context, stateDBPath string, sinceUnix float64) (reasoning []string, mcpCalls []string) {
	if stateDBPath == "" {
		return nil, nil
	}
	if _, err := os.Stat(stateDBPath); err != nil {
		return nil, nil
	}
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	const pyScript = `
import json, sqlite3, sys
db_path, since = sys.argv[1], float(sys.argv[2])
con = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
rows = con.execute(
    "SELECT reasoning, reasoning_content, tool_calls FROM messages WHERE timestamp >= ? ORDER BY id ASC",
    (since,),
).fetchall()
reasoning, calls = [], []
for r, rc, tc in rows:
    text = (r or rc or "").strip()
    if text and (not reasoning or reasoning[-1] != text):
        reasoning.append(text)
    if tc:
        try:
            items = json.loads(tc)
        except Exception:
            continue
        for item in items if isinstance(items, list) else []:
            fn = (item.get("function") or {})
            name = fn.get("name") or ""
            raw_args = fn.get("arguments") or "{}"
            try:
                args = json.loads(raw_args) if isinstance(raw_args, str) else raw_args
            except Exception:
                args = {}
            if name == "tool_call" and isinstance(args, dict):
                for c in args.get("calls") or []:
                    cname = c.get("name") or ""
                    cargs = c.get("arguments") or {}
                    calls.append(f"{cname}({json.dumps(cargs, ensure_ascii=False)})")
            elif name not in ("", "tool_describe", "tool_search"):
                calls.append(f"{name}({json.dumps(args, ensure_ascii=False)})")
print(json.dumps({"reasoning": reasoning, "mcp_calls": calls}, ensure_ascii=False))
`
	cmd := exec.CommandContext(qCtx, "python3", "-c", pyScript, stateDBPath, fmt.Sprintf("%.3f", sinceUnix))
	out, err := cmd.Output()
	if err != nil {
		return nil, nil
	}
	var parsed struct {
		Reasoning []string `json:"reasoning"`
		MCPCalls  []string `json:"mcp_calls"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, nil
	}
	return parsed.Reasoning, parsed.MCPCalls
}
