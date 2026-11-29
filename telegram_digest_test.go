package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDailyExpiryDigest(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("needs disposable PostgreSQL")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{schema, "TRUNCATE stock,expiry_digests,replenishment",
		`INSERT INTO stock VALUES ('milk','l','fridge','2020-01-01','food',1),
		('consumed','pcs','','2020-01-01','food',0), ('later','l','','2999-01-01','food',1)`} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	b := bot{app: app{db, "test"}, en: true}
	ctx := context.Background()
	const chat = 123
	command := func(text string) string {
		t.Helper()
		var u update
		u.Message.Chat.ID, u.Message.Text = chat, text
		msg, err := b.handle(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	if !strings.Contains(command("/digest"), "is off") || !strings.Contains(command("/digest 24:00"), "/digest off") {
		t.Fatal("unexpected initial settings")
	}
	command("/digest 09:00")
	if !strings.Contains(command("/digest"), "09:00 MSK") {
		t.Fatal("schedule was not saved")
	}
	calls := 0
	original := client.Transport
	defer func() { client.Transport = original }()
	client.Transport = telegramTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var msg struct {
			Text string
			Chat int64 `json:"chat_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Chat != chat || !strings.Contains(msg.Text, "milk · 1 l") || strings.Contains(msg.Text, "consumed") || strings.Contains(msg.Text, "later") {
			t.Fatalf("unexpected digest %#v", msg)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})
	tick := func(hour, day, want int) {
		t.Helper()
		worker := bot{app: app{db, "test"}, en: true}
		err := worker.sendDueDigest(ctx, chat, time.Date(2026, 11, day, hour, 0, 0, 0, time.UTC))
		if err != nil || calls != want {
			t.Fatalf("day %d hour %d: calls=%d want=%d err=%v", day, hour, calls, want, err)
		}
	}
	tick(5, 1, 0)
	tick(6, 1, 1)
	command("/digest off")
	command("/digest 10:00")
	tick(8, 1, 1)
	tick(6, 2, 1)
	tick(7, 2, 2)
	command("/digest off")
	tick(7, 3, 2)
	command("/digest 10:00")
	if _, err := db.Exec("UPDATE stock SET quantity=0 WHERE name='milk'"); err != nil {
		t.Fatal(err)
	}
	tick(7, 3, 2)
}
