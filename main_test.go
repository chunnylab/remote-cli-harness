package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilterRules(t *testing.T) {
	r := &FilterRules{
		VIPSenders:            []string{"boss@corp.com"},
		UrgentKeywords:        []string{"ด่วน", "invoice"},
		IgnoreSenders:         []string{"noreply@"},
		IgnoreListUnsubscribe: true,
	}

	if ok, _ := r.matchesUrgent("Boss <boss@corp.com>", "hi", false); !ok {
		t.Fatal("expected VIP sender to match")
	}
	if ok, _ := r.matchesUrgent("someone@x.com", "เรื่องด่วนมาก", false); !ok {
		t.Fatal("expected Thai urgent keyword to match")
	}
	if ok, _ := r.matchesUrgent("noreply@bank.com", "invoice", false); ok {
		t.Fatal("expected ignore_senders to block even with urgent keyword")
	}
	if ok, _ := r.matchesUrgent("promo@shop.com", "invoice", true); ok {
		t.Fatal("expected List-Unsubscribe newsletter to be ignored")
	}
}

func TestApprovalRegex(t *testing.T) {
	in := "ร่างเมลไว้แล้วครับ\n[APPROVAL_REQUIRED]\nส่งอีเมลถึง a@b.com เรื่องนัดประชุม\n[/APPROVAL_REQUIRED]"
	m := approvalRe.FindStringSubmatch(in)
	if len(m) != 2 || m[1] != "ส่งอีเมลถึง a@b.com เรื่องนัดประชุม" {
		t.Fatalf("unexpected match: %#v", m)
	}
}

func TestExtractThoughtLog(t *testing.T) {
	in := "สรุปอีเมลสำคัญ 1 ฉบับ และ Archive โปรโมชัน 2 ฉบับแล้วครับ\n\n[THOUGHT_LOG]\nวิธีคิด: คัดกรอง Canva และ Chess.com เป็นโปรโมชันเพราะมี List-Unsubscribe\nวิธีจัดการ: เรียก batch_modify_gmail_message_labels ถอด INBOX, UNREAD\n[/THOUGHT_LOG]"
	clean, thought := extractThoughtLog(in)
	if strings.Contains(clean, "THOUGHT_LOG") || !strings.Contains(clean, "สรุปอีเมลสำคัญ") {
		t.Fatalf("unexpected clean reply: %q", clean)
	}
	if !strings.Contains(thought, "batch_modify_gmail_message_labels") {
		t.Fatalf("unexpected thought log: %q", thought)
	}

	// Unclosed fallback must also strip from user reply and keep thought content.
	unclosed := "ผลลัพธ์ปกติ\n[THOUGHT_LOG]\nวิธีคิด: ทดสอบกรณีแท็กปิดหาย"
	clean2, thought2 := extractThoughtLog(unclosed)
	if clean2 != "ผลลัพธ์ปกติ" || !strings.Contains(thought2, "แท็กปิดหาย") {
		t.Fatalf("unclosed fallback failed: clean=%q thought=%q", clean2, thought2)
	}
}

func TestDecisionLoggerAndQuery(t *testing.T) {
	dir := t.TempDir()
	l := newDecisionLogger(dir, "")
	t1 := time.Date(2026, 11, 24, 8, 30, 0, 0, time.Local)
	t2 := time.Date(2026, 11, 25, 13, 0, 0, 0, time.Local)

	if err := l.record(t1, DecisionEntry{
		Kind:              "brief",
		Prompt:            "สรุปอีเมลรอบเช้า",
		ThoughtLog:        "วิธีคิด: พบโปรโมชัน Canva 2 ฉบับ\nวิธีจัดการ: Archive ด้วย batch_modify_gmail_message_labels",
		InternalReasoning: []string{"Classify Canva as promo"},
		MCPCalls:          []string{`mcp__google_workspace__batch_modify_gmail_message_labels({"remove_label_ids":["INBOX","UNREAD"]})`},
		Reply:             "ไม่มีอีเมลสำคัญใหม่ (Archive โปรโมชัน 2 ฉบับ)",
	}); err != nil {
		t.Fatal(err)
	}

	if err := l.record(t2, DecisionEntry{
		Kind:           "chat",
		Prompt:         "ลงนัดหมอฟันวันที่ 5 ธ.ค.",
		ThoughtLog:     "วิธีคิด: การสร้างนัดหมายต้องขออนุมัติก่อน",
		ApprovalAction: "สร้างกิจกรรม หาหมอฟัน วันที่ 2026-12-05 13:00-14:00",
		Reply:          "ต้องขออนุมัติก่อนสร้างกิจกรรม",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "2026-11-25.log")); err != nil {
		t.Fatalf("expected daily log file: %v", err)
	}

	outLatest := l.queryLogs("1", t2)
	if !strings.Contains(outLatest, "ลงนัดหมอฟัน") || strings.Contains(outLatest, "Canva") {
		t.Fatalf("unexpected /logs 1 output:\n%s", outLatest)
	}

	outToday := l.queryLogs("today", t2)
	if !strings.Contains(outToday, "2026-11-25") || strings.Contains(outToday, "Canva") {
		t.Fatalf("unexpected /logs today output:\n%s", outToday)
	}

	outSearch := l.queryLogs("search batch_modify", t2)
	if !strings.Contains(outSearch, "Canva") {
		t.Fatalf("unexpected /logs search output:\n%s", outSearch)
	}
}

func TestBuildHermesArgsMCPOnly(t *testing.T) {
	app := &App{
		cfg: &Config{
			WorkspaceDir: "/tmp/ws",
			Toolsets:     defaultMCPOnlyToolsets,
		},
	}
	args := app.buildHermesArgs("low", true, "เช็กเมล")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-t "+defaultMCPOnlyToolsets) {
		t.Fatalf("expected MCP-only toolsets flag in args: %v", args)
	}
	if !strings.Contains(joined, "[THOUGHT_LOG]") {
		t.Fatalf("expected mandatory thought log suffix in args: %v", args)
	}
}

func TestReadIMAPRespAndParseFetch(t *testing.T) {
	hdr1 := "From: =?UTF-8?B?RmFjZWJvb2s=?= <notification@facebookmail.com>\r\n" +
		"Subject: Alex Example sent you\r\n a message\r\n" +
		"Date: Tue, 17 Nov 2026 10:00:00 +0700\r\n" +
		"List-Unsubscribe: <mailto:x@y>\r\n\r\n"
	hdr2 := "From: boss@corp.com\r\nSubject: hi\r\n\r\n"
	raw := fmt.Sprintf("* 3 FETCH (X-GM-MSGID 1873429180530130405 UID 42 BODY[HEADER.FIELDS (FROM SUBJECT DATE LIST-UNSUBSCRIBE)] {%d}\r\n%s)\r\n", len(hdr1), hdr1) +
		fmt.Sprintf("* 4 FETCH (UID 43 X-GM-MSGID 255 BODY[HEADER.FIELDS (FROM SUBJECT DATE LIST-UNSUBSCRIBE)] {%d}\r\n%s)\r\n", len(hdr2), hdr2) +
		"* 5 EXISTS\r\n"
	r := bufio.NewReader(strings.NewReader(raw))
	var resps []imapResp
	for i := 0; i < 3; i++ {
		resp, err := readIMAPResp(r)
		if err != nil {
			t.Fatal(err)
		}
		resps = append(resps, resp)
	}
	if !existsRe.MatchString(resps[2].text) {
		t.Fatalf("EXISTS line lost after literals: %q", resps[2].text)
	}
	ms := parseFetch(resps)
	if len(ms) != 2 {
		t.Fatalf("want 2 emails, got %d", len(ms))
	}
	m := ms[0]
	if m.UID != 42 || m.MsgID != "19ffc1e9f1597de5" {
		t.Fatalf("bad ids: uid=%d msgid=%s", m.UID, m.MsgID)
	}
	if m.From != "Facebook <notification@facebookmail.com>" || m.Subject != "Alex Example sent you a message" || !m.ListUnsub {
		t.Fatalf("bad headers: %+v", m)
	}
	if m.Date.IsZero() {
		t.Fatal("date not parsed")
	}
	if ms[1].UID != 43 || ms[1].MsgID != "ff" || ms[1].ListUnsub {
		t.Fatalf("bad second email: %+v", ms[1])
	}
}

func TestParseSearch(t *testing.T) {
	got := parseSearch([]imapResp{{text: "* SEARCH 5 9 12"}, {text: "* OK x"}})
	if strings.Join(got, ",") != "5,9,12" {
		t.Fatalf("got %v", got)
	}
	if got := parseSearch([]imapResp{{text: "* SEARCH"}}); len(got) != 0 {
		t.Fatalf("empty search should yield nothing, got %v", got)
	}
}

func TestNotifiedStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notified.json")
	s, existed, err := openStore(path)
	if err != nil || existed {
		t.Fatalf("fresh store: existed=%v err=%v", existed, err)
	}
	emails := []emailMeta{{MsgID: "a"}, {MsgID: "b"}, {MsgID: ""}}
	if got := s.filterNew(emails); len(got) != 2 {
		t.Fatalf("want 2 new (empty id dropped), got %d", len(got))
	}
	if err := s.mark([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	// Simulate an entry older than retention; the next mark must prune it.
	s.ids["old"] = time.Now().Add(-notifiedRetention - time.Hour).Unix()
	if err := s.mark(nil); err != nil {
		t.Fatal(err)
	}

	s2, existed, err := openStore(path)
	if err != nil || !existed {
		t.Fatalf("reload: existed=%v err=%v", existed, err)
	}
	if !s2.has("a") || s2.has("b") || s2.has("old") {
		t.Fatalf("unexpected contents after reload: %v", s2.ids)
	}
	if got := s2.filterNew(emails); len(got) != 1 || got[0].MsgID != "b" {
		t.Fatalf("want only b new, got %+v", got)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("temp file left behind")
	}

	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, existed, err := openStore(path); existed || err == nil {
		t.Fatal("corrupt file must report existed=false with an error so it gets reseeded")
	}
}

func TestBuildBriefPrompt(t *testing.T) {
	p := buildBriefPrompt(nil, nil)
	if !strings.Contains(p, "ไม่มีอีเมลใหม่") || !strings.Contains(p, "ห้ามค้นหาอีเมลเอง") {
		t.Fatalf("empty prompt: %s", p)
	}
	p = buildBriefPrompt(nil, fmt.Errorf("dial timeout"))
	if !strings.Contains(p, "dial timeout") {
		t.Fatalf("error prompt: %s", p)
	}
	var many []emailMeta
	for i := 0; i < maxBriefEmails+3; i++ {
		many = append(many, emailMeta{MsgID: fmt.Sprintf("id%d", i), From: "x", Subject: "s"})
	}
	p = buildBriefPrompt(many, nil)
	if !strings.Contains(p, "ห้ามค้นหา is:unread") || !strings.Contains(p, "อีก 3 ฉบับ") || !strings.Contains(p, "batch_modify_gmail_message_labels") {
		t.Fatalf("list prompt missing rules, MCP archive rule, or overflow note: %s", p)
	}
	if strings.Contains(p, "Message ID id0 ") || !strings.Contains(p, fmt.Sprintf("Message ID id%d ", maxBriefEmails+2)) {
		t.Fatal("prompt should keep the newest emails when capped")
	}
}

func TestExpandHome(t *testing.T) {
	if got := expandHome("~/.local/bin/hermes", "/home/alice"); got != "/home/alice/.local/bin/hermes" {
		t.Fatalf("got %q", got)
	}
	if got := expandHome("~", "/home/alice"); got != "/home/alice" {
		t.Fatalf("got %q", got)
	}
	if got := expandHome("/usr/local/bin/hermes", "/home/alice"); got != "/usr/local/bin/hermes" {
		t.Fatalf("got %q", got)
	}
}

func TestWhoamiReply(t *testing.T) {
	got := whoamiReply(12345, 0, true)
	if !strings.Contains(got, "Chat ID: 12345") || !strings.Contains(got, "TELEGRAM_ALLOWED_CHAT_IDS=12345") || strings.Contains(got, "Topic ID") {
		t.Fatalf("unexpected bootstrap reply: %q", got)
	}
	gotTopic := whoamiReply(12345, 999, false)
	if !strings.Contains(gotTopic, "Chat ID: 12345") || !strings.Contains(gotTopic, "WATCH_TOPIC_ID=999") {
		t.Fatalf("unexpected topic reply: %q", gotTopic)
	}
}

func TestReadIMAPRespRejectsOversizedLiteral(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("* 1 FETCH (BODY[] {999999999}\r\n"))
	if _, err := readIMAPResp(r); err == nil {
		t.Fatal("expected error for oversized IMAP literal")
	}
}

func TestNewApprovalID(t *testing.T) {
	a, b := newApprovalID(), newApprovalID()
	if len(a) != 16 || a == b {
		t.Fatalf("expected distinct 16-char hex IDs, got %q and %q", a, b)
	}
}
