package main

import (
	"context"
	"fmt"
	"log"
	"strings"
)

// maxBriefEmails caps the list sent to Hermes so a backlog cannot blow up
// the prompt. Emails past the cap are still marked as notified.
const maxBriefEmails = 40

// runBrief decides in Go which emails are new, so Hermes never re-reports
// mail it already summarized. IDs are recorded only after Telegram delivery.
func (a *App) runBrief(ctx context.Context, chatID int64, header string) {
	if a.cfg.IMAPEmail == "" || a.cfg.IMAPAppPassword == "" {
		a.handleAgentTurnWithKind(ctx, chatID, a.cfg.CronPrompt, false, header, "brief")
		return
	}
	emails, err := a.fetchUnread(ctx)
	var fresh []emailMeta
	if err != nil {
		log.Printf("brief: fetch unread failed: %v", err)
	} else {
		fresh = a.store.filterNew(emails)
		log.Printf("brief: %d unread in last %d days, %d not yet notified", len(emails), briefLookbackDays, len(fresh))
	}
	if !a.handleAgentTurnWithKind(ctx, chatID, buildBriefPrompt(fresh, err), false, header, "brief") || len(fresh) == 0 {
		return
	}
	if err := a.store.mark(msgIDs(fresh)); err != nil {
		log.Printf("notified store save error: %v", err)
	}
}

func buildBriefPrompt(fresh []emailMeta, fetchErr error) string {
	var b strings.Builder
	b.WriteString("สรุปอีเมลใหม่และตารางนัดหมาย Google Calendar วันนี้แบบกระชับ\n\n")
	switch {
	case fetchErr != nil:
		fmt.Fprintf(&b, "ระบบตรวจอีเมลรอบนี้ไม่สำเร็จ (%s) ห้ามค้นหาอีเมลเอง ให้บอกผู้ใช้หนึ่งบรรทัดว่าตรวจอีเมลรอบนี้ไม่สำเร็จ แล้วสรุปเฉพาะตารางนัดหมายวันนี้\n", fetchErr)
	case len(fresh) == 0:
		b.WriteString("ไม่มีอีเมลใหม่ตั้งแต่การแจ้งครั้งก่อน ห้ามค้นหาอีเมลเอง ให้ตอบหนึ่งบรรทัดว่าไม่มีอีเมลใหม่ แล้วสรุปตารางนัดหมายวันนี้\n")
	default:
		fmt.Fprintf(&b, "อีเมลที่ยังไม่อ่านและยังไม่เคยแจ้งผู้ใช้ %d ฉบับ (ระบบตัดฉบับที่เคยแจ้งแล้วออกให้แล้ว):\n", len(fresh))
		shown := fresh
		if len(shown) > maxBriefEmails {
			shown = shown[len(shown)-maxBriefEmails:]
		}
		for i, m := range shown {
			fmt.Fprintf(&b, "%d. Message ID %s | จาก: %q | หัวข้อ: %q", i+1, m.MsgID, m.From, m.Subject)
			if !m.Date.IsZero() {
				fmt.Fprintf(&b, " | วันที่: %s", m.Date.Format("2006-01-02 15:04"))
			}
			if m.ListUnsub {
				b.WriteString(" | มี List-Unsubscribe")
			}
			b.WriteString("\n")
		}
		if n := len(fresh) - len(shown); n > 0 {
			fmt.Fprintf(&b, "(และอีก %d ฉบับที่เก่ากว่า ไม่ต้องสรุป ให้บอกจำนวนไว้)\n", n)
		}
		b.WriteString("\nกติกา:\n" +
			"- สรุปเฉพาะอีเมลในรายการนี้ ห้ามค้นหา is:unread หรืออีเมลอื่นเพิ่มเอง\n" +
			"- ใช้เฉพาะเครื่องมือ MCP (mcp__google_workspace__*) เท่านั้น ห้ามใช้ CLI หรือ API ตรง\n" +
			"- สำหรับฉบับที่เป็นโปรโมชัน, newsletter, หรือการตลาดชัดเจน: ให้เรียก MCP batch_modify_gmail_message_labels เพื่อ Archive และทำเครื่องหมายว่าอ่านแล้ว (remove_label_ids=[\"INBOX\", \"UNREAD\"]) หรือถ้าเป็นขยะ/spam ชัดเจนให้ลบลงถังขยะ (add_label_ids=[\"TRASH\"], remove_label_ids=[\"INBOX\", \"UNREAD\"]) ทันที แล้วแจ้งสรุป 1 บรรทัดว่าจัดการ Archive หรือลบโปรโมชันไปกี่ฉบับ\n" +
			"- สำหรับฉบับที่สำคัญ: ถ้าต้องการเนื้อหา ให้อ่านด้วย MCP get_gmail_message_content หรือ get_gmail_messages_content_batch ตาม Message ID ด้านบน แล้วสรุปใจความสำคัญโดยคงไว้ใน INBOX\n" +
			"- ถ้าไม่มีฉบับที่สำคัญ ให้ตอบหนึ่งบรรทัดว่าไม่มีอีเมลใหม่ที่ต้องสนใจ (พร้อมแจ้งจำนวนโปรโมชันที่ Archive/ลบไป)\n")
	}
	return b.String()
}

// seedStore runs once when no state file exists: every email that is unread
// right now was already shown by earlier briefs, so record it as notified.
func (a *App) seedStore(ctx context.Context) {
	emails, err := a.fetchUnread(ctx)
	if err != nil {
		log.Printf("notified store seed failed (will retry on next start): %v", err)
		return
	}
	if err := a.store.mark(msgIDs(emails)); err != nil {
		log.Printf("notified store seed save error: %v", err)
		return
	}
	log.Printf("notified store seeded with %d existing unread emails", len(emails))
}
