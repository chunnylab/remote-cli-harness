package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// briefLookbackDays bounds the unread search so the store never has to hold
// more than a few weeks of IDs.
const briefLookbackDays = 14

const headerFetchItems = "(UID X-GM-MSGID BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE LIST-UNSUBSCRIBE)])"

type FilterRules struct {
	VIPSenders            []string `json:"vip_senders"`
	UrgentKeywords        []string `json:"urgent_keywords"`
	IgnoreSenders         []string `json:"ignore_senders"`
	IgnoreListUnsubscribe bool     `json:"ignore_list_unsubscribe"`
}

func loadRules(path string) *FilterRules {
	b, err := os.ReadFile(path)
	if err != nil {
		return &FilterRules{IgnoreListUnsubscribe: true}
	}
	var r FilterRules
	if err := json.Unmarshal(b, &r); err != nil {
		log.Printf("Failed to parse rules.json (%s): %v", path, err)
		return &FilterRules{IgnoreListUnsubscribe: true}
	}
	return &r
}

func (r *FilterRules) matchesUrgent(from, subject string, hasListUnsub bool) (bool, string) {
	fromLow := strings.ToLower(from)
	subjLow := strings.ToLower(subject)

	for _, ig := range r.IgnoreSenders {
		if ig != "" && strings.Contains(fromLow, strings.ToLower(ig)) {
			return false, ""
		}
	}
	if r.IgnoreListUnsubscribe && hasListUnsub {
		return false, ""
	}
	for _, vip := range r.VIPSenders {
		if vip != "" && strings.Contains(fromLow, strings.ToLower(vip)) {
			return true, "VIP: " + vip
		}
	}
	for _, kw := range r.UrgentKeywords {
		if kw != "" && strings.Contains(subjLow, strings.ToLower(kw)) {
			return true, "Keyword: " + kw
		}
	}
	return false, ""
}

func decodeMIMEHeader(s string) string {
	dec := new(mime.WordDecoder)
	out, err := dec.DecodeHeader(s)
	if err != nil {
		return s
	}
	return out
}

func (a *App) setIMAPStatus(s string) {
	a.imapStatusMu.Lock()
	a.imapStatus = s
	a.imapStatusMu.Unlock()
}

// --- Minimal IMAP client ---

// imapResp is one logical server response line. Literal payloads ({n}) are
// kept out of text so regexes on text never match email content.
type imapResp struct {
	text string
	lits [][]byte
}

type imapConn struct {
	conn   net.Conn
	r      *bufio.Reader
	tagSeq int
	stop   func() bool
}

var literalRe = regexp.MustCompile(`\{(\d+)\}$`)

func dialIMAP(ctx context.Context, host, email, pass string) (*imapConn, error) {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", host, &tls.Config{MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, err
	}
	c := &imapConn{conn: conn, r: bufio.NewReader(conn)}
	c.stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
	if _, err := c.readResp(15 * time.Second); err != nil {
		c.Close()
		return nil, fmt.Errorf("greeting: %w", err)
	}
	if _, err := c.cmd("LOGIN " + imapQuote(email) + " " + imapQuote(pass)); err != nil {
		c.Close()
		return nil, fmt.Errorf("login: %w", err)
	}
	return c, nil
}

func (c *imapConn) Close() {
	c.stop()
	_ = c.conn.Close()
}

func (c *imapConn) nextTag() string {
	c.tagSeq++
	return fmt.Sprintf("A%04d", c.tagSeq)
}

func (c *imapConn) write(line string) error {
	_ = c.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err := fmt.Fprintf(c.conn, "%s\r\n", line)
	return err
}

func (c *imapConn) readResp(timeout time.Duration) (imapResp, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
	return readIMAPResp(c.r)
}

const maxIMAPLiteralBytes = 2 << 20 // 2 MiB; we only fetch message headers

func readIMAPResp(r *bufio.Reader) (imapResp, error) {
	var resp imapResp
	var sb strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return resp, err
		}
		line = strings.TrimRight(line, "\r\n")
		sb.WriteString(line)
		m := literalRe.FindStringSubmatch(line)
		if m == nil {
			resp.text = sb.String()
			return resp, nil
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 0 || n > maxIMAPLiteralBytes {
			return resp, fmt.Errorf("IMAP literal size %q out of bounds (max %d)", m[1], maxIMAPLiteralBytes)
		}
		lit := make([]byte, n)
		if _, err := io.ReadFull(r, lit); err != nil {
			return resp, err
		}
		resp.lits = append(resp.lits, lit)
	}
}

func (c *imapConn) cmd(command string) ([]imapResp, error) {
	tag := c.nextTag()
	if err := c.write(tag + " " + command); err != nil {
		return nil, err
	}
	var out []imapResp
	for {
		r, err := c.readResp(60 * time.Second)
		if err != nil {
			return out, err
		}
		if strings.HasPrefix(r.text, tag+" OK") {
			return out, nil
		}
		if strings.HasPrefix(r.text, tag+" NO") || strings.HasPrefix(r.text, tag+" BAD") {
			return out, fmt.Errorf("IMAP command failed: %s", r.text)
		}
		out = append(out, r)
	}
}

func imapQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// --- Parsing ---

type emailMeta struct {
	UID       uint32
	MsgID     string // X-GM-MSGID as lowercase hex = Gmail API message ID
	From      string
	Subject   string
	Date      time.Time
	ListUnsub bool
}

var (
	existsRe  = regexp.MustCompile(`^\*\s+(\d+)\s+EXISTS`)
	fetchRe   = regexp.MustCompile(`^\*\s+\d+\s+FETCH\s`)
	uidRe     = regexp.MustCompile(`\bUID (\d+)`)
	gmMsgIDRe = regexp.MustCompile(`X-GM-MSGID (\d+)`)
	uidNextRe = regexp.MustCompile(`\[UIDNEXT (\d+)\]`)
)

func parseFetch(resps []imapResp) []emailMeta {
	var out []emailMeta
	for _, r := range resps {
		if !fetchRe.MatchString(r.text) {
			continue
		}
		var m emailMeta
		if g := uidRe.FindStringSubmatch(r.text); g != nil {
			n, _ := strconv.ParseUint(g[1], 10, 32)
			m.UID = uint32(n)
		}
		if g := gmMsgIDRe.FindStringSubmatch(r.text); g != nil {
			if n, err := strconv.ParseUint(g[1], 10, 64); err == nil {
				m.MsgID = strconv.FormatUint(n, 16)
			}
		}
		if len(r.lits) > 0 {
			raw := append(bytes.TrimRight(r.lits[0], "\r\n"), "\r\n\r\n"...)
			if msg, err := mail.ReadMessage(bytes.NewReader(raw)); err == nil {
				m.From = decodeMIMEHeader(msg.Header.Get("From"))
				m.Subject = decodeMIMEHeader(msg.Header.Get("Subject"))
				m.ListUnsub = msg.Header.Get("List-Unsubscribe") != ""
				if d, err := msg.Header.Date(); err == nil {
					m.Date = d
				}
			}
		}
		out = append(out, m)
	}
	return out
}

func parseSearch(resps []imapResp) []string {
	var uids []string
	for _, r := range resps {
		if rest, ok := strings.CutPrefix(r.text, "* SEARCH"); ok {
			uids = append(uids, strings.Fields(rest)...)
		}
	}
	return uids
}

// --- Brief: unread candidates ---

// fetchUnread returns unread INBOX emails from the last briefLookbackDays,
// read-only (EXAMINE + BODY.PEEK never change flags).
func (a *App) fetchUnread(ctx context.Context) ([]emailMeta, error) {
	if a.cfg.IMAPEmail == "" || a.cfg.IMAPAppPassword == "" {
		return nil, fmt.Errorf("IMAP not configured")
	}
	c, err := dialIMAP(ctx, a.cfg.IMAPHost, a.cfg.IMAPEmail, a.cfg.IMAPAppPassword)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if _, err := c.cmd("EXAMINE INBOX"); err != nil {
		return nil, fmt.Errorf("examine: %w", err)
	}
	since := time.Now().AddDate(0, 0, -briefLookbackDays).Format("2-Jan-2006")
	resps, err := c.cmd("UID SEARCH UNSEEN SINCE " + since)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	uids := parseSearch(resps)
	if len(uids) == 0 {
		return nil, nil
	}
	resps, err = c.cmd("UID FETCH " + strings.Join(uids, ",") + " " + headerFetchItems)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	_, _ = c.cmd("LOGOUT")
	return parseFetch(resps), nil
}

// --- IDLE watcher for urgent emails ---

func (a *App) runIMAPWatcher(ctx context.Context) {
	backoff := 5 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		err := a.imapIdleSession(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 5*time.Minute {
			backoff = 5 * time.Second
		}
		a.setIMAPStatus("reconnecting: " + err.Error())
		log.Printf("IMAP session ended: %v (reconnecting in %s)", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 60*time.Second {
			backoff *= 2
		}
	}
}

func (a *App) imapIdleSession(ctx context.Context) error {
	c, err := dialIMAP(ctx, a.cfg.IMAPHost, a.cfg.IMAPEmail, a.cfg.IMAPAppPassword)
	if err != nil {
		return err
	}
	defer c.Close()

	// EXAMINE is read-only so we never mutate flags.
	selResps, err := c.cmd("EXAMINE INBOX")
	if err != nil {
		return fmt.Errorf("examine: %w", err)
	}
	var lastUID uint32
	for _, r := range selResps {
		if m := uidNextRe.FindStringSubmatch(r.text); m != nil {
			n, _ := strconv.ParseUint(m[1], 10, 32)
			lastUID = uint32(n) - 1
		}
	}
	if lastUID == 0 {
		return fmt.Errorf("examine: no UIDNEXT in response")
	}
	a.setIMAPStatus(fmt.Sprintf("connected (last UID=%d)", lastUID))
	log.Printf("IMAP IDLE connected to %s (last UID=%d)", a.cfg.IMAPHost, lastUID)

	// Refresh IDLE every 20 minutes (RFC 2177, Gmail drops at ~29 min).
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tag := c.nextTag()
		if err := c.write(tag + " IDLE"); err != nil {
			return err
		}
		r, err := c.readResp(15 * time.Second)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(r.text, "+") {
			return fmt.Errorf("IDLE not accepted: %s", r.text)
		}

		changed := false
		idleDeadline := time.Now().Add(20 * time.Minute)
		for time.Now().Before(idleDeadline) {
			r, err := c.readResp(time.Until(idleDeadline))
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					break
				}
				return err
			}
			if existsRe.MatchString(r.text) {
				changed = true
				break
			}
		}

		if err := c.write("DONE"); err != nil {
			return err
		}
		for {
			r, err := c.readResp(15 * time.Second)
			if err != nil {
				return err
			}
			if strings.HasPrefix(r.text, tag+" ") {
				break
			}
		}

		if changed {
			if lastUID, err = a.checkNewSince(ctx, c, lastUID); err != nil {
				return err
			}
			a.setIMAPStatus(fmt.Sprintf("connected (last UID=%d)", lastUID))
		}
	}
}

// checkNewSince inspects messages with UID > lastUID and returns the new high
// UID. UIDs stay stable when other mail is archived or deleted, unlike
// sequence numbers.
func (a *App) checkNewSince(ctx context.Context, c *imapConn, lastUID uint32) (uint32, error) {
	resps, err := c.cmd(fmt.Sprintf("UID FETCH %d:* %s", lastUID+1, headerFetchItems))
	if err != nil {
		return lastUID, fmt.Errorf("fetch new: %w", err)
	}
	maxUID := lastUID
	for _, m := range parseFetch(resps) {
		// "n:*" always returns the highest message, even when its UID < n.
		if m.UID <= lastUID {
			continue
		}
		if m.UID > maxUID {
			maxUID = m.UID
		}
		a.inspectNewEmail(ctx, m)
	}
	return maxUID, nil
}

func (a *App) inspectNewEmail(ctx context.Context, m emailMeta) {
	if a.store.has(m.MsgID) {
		log.Printf("IMAP skipped already-notified email (uid=%d, id=%s)", m.UID, m.MsgID)
		return
	}
	rules := loadRules(a.cfg.RulesPath)
	matched, reason := rules.matchesUrgent(m.From, m.Subject, m.ListUnsub)
	if !matched {
		log.Printf("IMAP skipped non-urgent email (uid=%d, from=%q)", m.UID, m.From)
		return
	}

	log.Printf("IMAP urgent match (%s): id=%s from=%q subject=%q -> waking Hermes", reason, m.MsgID, m.From, m.Subject)
	prompt := fmt.Sprintf(
		"มีอีเมลด่วนเข้ามาใหม่ (ตรงเงื่อนไข %s) Gmail Message ID: %s จาก: %q หัวข้อ: %q\nกรุณาใช้เฉพาะ MCP tool (get_gmail_message_content) อ่านอีเมลตาม Message ID นี้ แล้วสรุปใจความสำคัญ พร้อมแนะนำ action ที่ควรทำ (ถ้าควรตอบกลับ ให้ใช้ MCP draft_gmail_message สร้าง Draft รอไว้ แต่ห้ามส่งจริง)",
		reason, m.MsgID, m.From, m.Subject,
	)
	go func() {
		if a.handleAgentTurnWithKind(ctx, a.cfg.DefaultChatID, prompt, false, "🚨 อีเมลด่วน ("+reason+")", "urgent") {
			if err := a.store.mark([]string{m.MsgID}); err != nil {
				log.Printf("notified store save error: %v", err)
			}
		}
	}()
}
