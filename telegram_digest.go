package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf16"
)

var moscow = time.FixedZone("MSK", 3*60*60)

func (b bot) configureDigest(ctx context.Context, chat int64, args []string) (string, error) {
	help := b.tr("/digest 09:00 — включить или изменить время (МСК), /digest off — выключить.", "/digest 09:00 to enable or change time (Moscow), /digest off to disable.")
	if len(args) == 0 {
		var at string
		err := b.db.QueryRowContext(ctx, "SELECT to_char(send_at,'HH24:MI') FROM expiry_digests WHERE chat=$1 AND send_at IS NOT NULL", chat).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return b.tr("Сводка выключена. ", "Daily digest is off. ") + help, nil
		}
		return b.tr("Сводка в ", "Daily digest at ") + at + " MSK. " + help, err
	}
	if len(args) != 1 {
		return help, nil
	}
	if args[0] == "off" {
		_, err := b.db.ExecContext(ctx, "UPDATE expiry_digests SET send_at=NULL WHERE chat=$1", chat)
		return b.tr("Сводка выключена.", "Daily digest is off."), err
	}
	at, err := time.Parse("15:04", args[0])
	if err != nil || at.Format("15:04") != args[0] {
		return help, nil
	}
	_, err = b.db.ExecContext(ctx, "INSERT INTO expiry_digests(chat,send_at) VALUES ($1,$2) ON CONFLICT(chat) DO UPDATE SET send_at=excluded.send_at", chat, args[0])
	return b.tr("Сводка в ", "Daily digest at ") + args[0] + " MSK.", err
}

func (b bot) runDigests(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		for chat := range b.users {
			if err := b.sendDueDigest(ctx, chat, time.Now()); err != nil {
				log.Print("Telegram expiry digest check or delivery failed")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (b bot) sendDueDigest(ctx context.Context, chat int64, now time.Time) error {
	now = now.In(moscow)
	day, clock := now.Format("2006-01-02"), now.Format("15:04")
	// Serialize schedule changes and concurrent workers for this chat.
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT chat FROM expiry_digests WHERE chat=$1 AND send_at <= $2::time
 AND (last_day IS NULL OR last_day < $3::date) FOR UPDATE`, chat, clock, day).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := items(ctx, tx, "expire", "")
	if err != nil {
		return err
	}
	// Commit before contacting Telegram: a lost response must not cause a duplicate.
	if _, err = tx.ExecContext(ctx, "UPDATE expiry_digests SET last_day=$2 WHERE chat=$1", chat, day); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil || len(rows) == 0 {
		return err
	}
	return b.rpc(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": b.digestText(rows)}, nil)
}

func (b bot) digestText(rows []Item) string {
	var msg strings.Builder
	msg.WriteString(b.tr("Сроки годности", "Expiry dates"))
	length := msg.Len()
	for i, x := range rows {
		line := fmt.Sprintf("\n%s · %s · %g %s", x.Expiry, x.Name, x.Quantity, x.Unit)
		if x.Location != "" {
			line += " · " + x.Location
		}
		length += len(utf16.Encode([]rune(line)))
		if length > 4000 {
			fmt.Fprintf(&msg, b.tr("\nЕщё %d · /expire", "\n%d more · /expire"), len(rows)-i)
			break
		}
		msg.WriteString(line)
	}
	return msg.String()
}
