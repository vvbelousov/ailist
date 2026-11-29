package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "github.com/lib/pq"
	"strings"
	"time"
)

type Op struct {
	Action      string   `json:"action"`
	Name        string   `json:"name"`
	Unit        string   `json:"unit"`
	Quantity    *float64 `json:"quantity,omitempty"`
	Location    string   `json:"location"`
	Expiry      string   `json:"expiry"`
	Category    string   `json:"category"`
	Destination string   `json:"destination,omitempty"`
}
type Item struct {
	Minimum *float64 `json:"minimum,omitempty"`
	Target  *float64 `json:"target,omitempty"`
	Buy     *float64 `json:"buy,omitempty"`

	Name     string  `json:"name"`
	Unit     string  `json:"unit"`
	Quantity float64 `json:"quantity"`
	Location string  `json:"location"`
	Expiry   string  `json:"expiry"`
	Category string  `json:"category"`
}
type Batch struct {
	ID  string `json:"id"`
	Ops []Op   `json:"ops"`
}

var invalid = errors.New("invalid request")

func checkOps(ops []Op) error {
	if len(ops) == 0 || len(ops) > 50 {
		return invalid
	}
	for i := range ops {
		o := &ops[i]
		o.Name = strings.ToLower(strings.TrimSpace(o.Name))
		o.Unit = strings.ToLower(strings.TrimSpace(o.Unit))
		o.Location = strings.ToLower(strings.TrimSpace(o.Location))
		o.Destination = strings.ToLower(strings.TrimSpace(o.Destination))
		if o.Name == "" || len(o.Name) > 240 || len(o.Unit) > 40 || o.Unit == "" || len(o.Location) > 160 || len(o.Destination) > 160 {
			return invalid
		}
		switch o.Category {
		case "", "food", "medicine", "supplies", "other":
		default:
			return invalid
		}
		if o.Expiry != "" {
			if _, err := time.Parse("2006-01-02", o.Expiry); err != nil {
				return invalid
			}
		}
		switch o.Action {
		case "set", "add", "consume", "move":
		default:
			return invalid
		}
		if o.Quantity == nil || *o.Quantity < 0 || *o.Quantity > 1e9 || (o.Action != "set" && *o.Quantity == 0) {
			return invalid
		}
		if o.Action == "move" && (o.Destination == "" || o.Destination == o.Location) {
			return invalid
		}
	}
	return nil
}

const schema = `
CREATE TABLE IF NOT EXISTS stock(name text NOT NULL, unit text NOT NULL, location text NOT NULL, expiry text NOT NULL, category text NOT NULL, quantity numeric NOT NULL CHECK(quantity>=0), PRIMARY KEY(name,unit,location,expiry));
CREATE TABLE IF NOT EXISTS events(id text PRIMARY KEY, digest bytea NOT NULL, ops jsonb NOT NULL, created timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS drafts(chat bigint PRIMARY KEY, id text NOT NULL, ops jsonb NOT NULL);
CREATE TABLE IF NOT EXISTS replenishment(name text NOT NULL,unit text NOT NULL,minimum numeric NOT NULL CHECK(minimum>=0),target numeric NOT NULL CHECK(target>minimum),PRIMARY KEY(name,unit));
CREATE TABLE IF NOT EXISTS shopping_menus(chat bigint PRIMARY KEY, version bigint NOT NULL, offers jsonb NOT NULL);
CREATE TABLE IF NOT EXISTS expiry_digests(chat bigint PRIMARY KEY, send_at time, last_day date);
CREATE TABLE IF NOT EXISTS bot_cursor(singleton boolean PRIMARY KEY DEFAULT TRUE CHECK(singleton), next_id bigint NOT NULL);
`

func apply(ctx context.Context, db *sql.DB, b Batch) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := applyTx(ctx, tx, b); err != nil {
		return err
	}
	return tx.Commit()
}

func applyTx(ctx context.Context, tx *sql.Tx, b Batch) error {
	if len(b.ID) < 8 || len(b.ID) > 128 {
		return invalid
	}
	if err := checkOps(b.Ops); err != nil {
		return err
	}
	data, err := json.Marshal(b.Ops)
	if err != nil {
		return invalid
	}
	hash := sha256.Sum256(data)
	// Serialize household writes, including requests touching the same lots in opposite orders.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(810151)"); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO events(id,digest,ops) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", b.ID, hash[:], string(data))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var same bool
		err = tx.QueryRowContext(ctx, "SELECT digest=$2 FROM events WHERE id=$1", b.ID, hash[:]).Scan(&same)
		if err != nil {
			return err
		}
		if !same {
			return invalid
		}
		return nil
	}
	for _, o := range b.Ops {
		if o.Action == "move" || o.Action == "consume" {
			res, err = tx.ExecContext(ctx, `UPDATE stock SET quantity=quantity-$5 WHERE name=$1 AND unit=$2 AND location=$3 AND expiry=$4 AND quantity >= $5`, o.Name, o.Unit, o.Location, o.Expiry, *o.Quantity)
			if err != nil {
				return err
			}
			n, _ = res.RowsAffected()
			if n != 1 {
				return fmt.Errorf("%w: insufficient stock", invalid)
			}
			if o.Action == "consume" {
				continue
			}
			o.Location = o.Destination
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO stock VALUES($1,$2,$3,$4,COALESCE(NULLIF($5,''),'other'),$6)
 ON CONFLICT(name,unit,location,expiry) DO UPDATE SET quantity=CASE WHEN $7='set' THEN excluded.quantity ELSE stock.quantity+excluded.quantity END,category=COALESCE(NULLIF($5,''),stock.category)`, o.Name, o.Unit, o.Location, o.Expiry, o.Category, *o.Quantity, o.Action)
		if err != nil {
			return err
		}
	}
	return nil
}
type itemQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func items(ctx context.Context, db itemQuerier, mode, q string) ([]Item, error) {
	if mode == "" {
		mode = "list"
	}
	if mode != "list" && mode != "expire" && mode != "shopping" {
		return nil, invalid
	}
	query := `SELECT name,unit,location,expiry,category,quantity,r.minimum,r.target,NULL::numeric
 FROM stock LEFT JOIN replenishment r USING(name,unit) WHERE strpos(lower(name),lower($1))>0`
	switch mode {
	case "expire":
		query += ` AND quantity>0 AND NULLIF(expiry,'')::date<=(now() AT TIME ZONE 'Europe/Moscow')::date+7`
	case "shopping":
		query = `SELECT name,unit,
 CASE WHEN min(location)=max(location) THEN min(location) ELSE '' END AS location,
 '' AS expiry,min(category),sum(quantity),r.minimum,r.target,r.target-sum(quantity)
 FROM stock LEFT JOIN replenishment r USING(name,unit)
 WHERE strpos(lower(name),lower($1))>0
 GROUP BY name,unit,r.minimum,r.target
 HAVING sum(quantity)<=coalesce(r.minimum,0)`
	}
	rows, err := db.QueryContext(ctx, query+" ORDER BY name,expiry,location,unit", q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var x Item
		if err = rows.Scan(&x.Name, &x.Unit, &x.Location, &x.Expiry, &x.Category, &x.Quantity, &x.Minimum, &x.Target, &x.Buy); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
