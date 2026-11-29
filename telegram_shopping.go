package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func (b bot) shoppingMenu(ctx context.Context, chat, version int64, rows []Item, keyboard *[][]button) (string, error) {
	offers := map[string]Item{}
	var message strings.Builder
	for i, row := range rows {
		line := fmt.Sprintf("%d. %s · %s %g %s", i+1, row.Name, b.tr("остаток", "on hand"), row.Quantity, row.Unit)
		if row.Buy != nil {
			line += fmt.Sprintf(" · %s %g %s", b.tr("купить", "buy"), *row.Buy, row.Unit)
		}
		if i >= 40 || len([]rune(message.String()+line)) > 3700 {
			message.WriteString(b.tr("Для остальных позиций: /shopping название", "For more items: /shopping name"))
			break
		}
		fmt.Fprintln(&message, line)
		digest := sha256.Sum256([]byte(row.Name + "\x00" + row.Unit))
		key := fmt.Sprintf("%x", digest[:12])
		offers[key] = row
		*keyboard = append(*keyboard, []button{{b.tr("Купил", "Bought") + " · " + row.Name, fmt.Sprintf("buy %d %s", version, key)}})
	}
	raw, err := json.Marshal(offers)
	if err != nil {
		return "", err
	}
	_, err = b.db.ExecContext(ctx, `INSERT INTO shopping_menus VALUES($1,$2,$3) ON CONFLICT(chat) DO UPDATE SET version=excluded.version,offers=excluded.offers WHERE shopping_menus.version<>excluded.version`, chat, version, string(raw))
	if len(rows) == 0 {
		return b.tr("Список пуст.", "No matching items."), err
	}
	return message.String(), err
}

func (b bot) purchaseDraft(ctx context.Context, chat, update int64, version, key string) (string, error) {
	menu, err := strconv.ParseInt(version, 10, 64)
	if err != nil {
		return b.stale(), nil
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var raw []byte
	// Claim the precise row that was displayed. Repeated taps cannot create another receipt.
	err = tx.QueryRowContext(ctx, `SELECT offers->$3::text FROM shopping_menus WHERE chat=$1 AND version=$2 AND jsonb_exists(offers,$3) FOR UPDATE`, chat, menu, key).Scan(&raw)
	id := fmt.Sprintf("tg-%d-%d", chat, update)
	if errors.Is(err, sql.ErrNoRows) {
		prior, e := readDraft(ctx, tx, chat, id)
		if e == nil {
			return b.preview(prior.ID, prior.Ops), nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return "", e
		}
		return b.stale(), nil
	}
	if err != nil {
		return "", err
	}
	var row Item
	if err = json.Unmarshal(raw, &row); err != nil {
		return "", err
	}
	quantity := 1.
	if row.Buy != nil {
		quantity = *row.Buy
	}
	ops := []Op{{Action: "add", Name: row.Name, Unit: row.Unit, Location: row.Location, Category: row.Category, Quantity: &quantity}}
	data, err := json.Marshal(ops)
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE shopping_menus SET offers=offers-$2::text WHERE chat=$1", chat, key); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO drafts VALUES($1,$2,$3) ON CONFLICT(chat) DO UPDATE SET id=excluded.id,ops=excluded.ops", chat, id, string(data)); err != nil {
		return "", err
	}
	return b.preview(id, ops), tx.Commit()
}
