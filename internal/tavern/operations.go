package tavern

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type operation struct {
	Type         string `json:"type"`
	AdventurerID int32  `json:"adventurer_id"`
	ItemID       int32  `json:"item_id,omitempty"`
	Quantity     int32  `json:"quantity,omitempty"`
	GoldEarned   int64  `json:"gold_earned,omitempty"`
}

func execute(ctx context.Context, db *sql.DB, key string, op operation) (result, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result{}, err
	}
	defer tx.Rollback()
	req, err := json.Marshal(op)
	if err != nil {
		return result{}, err
	}
	var inserted string
	err = tx.QueryRowContext(ctx, `INSERT INTO operations (key,request) VALUES ($1,$2::jsonb) ON CONFLICT (key) DO NOTHING RETURNING key`, key, string(req)).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		var same bool
		var status int
		var body string
		// A new READ COMMITTED snapshot sees the winner after a conflicting insert waits.
		if err = tx.QueryRowContext(ctx, `SELECT request = $2::jsonb, http_status, response_body FROM operations WHERE key=$1`, key, string(req)).Scan(&same, &status, &body); err != nil {
			return result{}, err
		}
		if err = tx.Commit(); err != nil {
			return result{}, err
		}
		if !same {
			return failure("idempotency_conflict"), nil
		}
		return result{status, []byte(body)}, nil
	}
	if err != nil {
		return result{}, err
	}
	res, err := apply(ctx, tx, op)
	if err != nil {
		return result{}, err
	}
	if err := checkUpdate(tx.ExecContext(ctx, `UPDATE operations SET http_status=$2,response_body=$3 WHERE key=$1`, key, res.status, string(res.body))); err != nil {
		return result{}, err
	}
	if err = tx.Commit(); err != nil {
		return result{}, err
	}
	return res, nil
}

func checkUpdate(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("expected one updated row, got %d", n)
	}
	return nil
}

func apply(ctx context.Context, tx *sql.Tx, op operation) (result, error) {
	var item Item
	if op.Type == "order" {
		err := tx.QueryRowContext(ctx,
			"SELECT category, price_gp, stock FROM items WHERE id=$1 FOR UPDATE", op.ItemID,
		).Scan(&item.Category, &item.Price, &item.Stock)
		if errors.Is(err, sql.ErrNoRows) {
			return failure("item_not_found"), nil
		}
		if err != nil {
			return result{}, err
		}
	}

	var hero Adventurer
	err := tx.QueryRowContext(ctx,
		"SELECT character_class, gold_pieces FROM adventurers WHERE id=$1 FOR UPDATE", op.AdventurerID,
	).Scan(&hero.Class, &hero.Gold)
	if errors.Is(err, sql.ErrNoRows) {
		return failure("adventurer_not_found"), nil
	}
	if err != nil {
		return result{}, err
	}

	if op.Type == "loot" {
		if !canCredit(hero.Gold, op.GoldEarned) {
			return failure("balance_limit_exceeded"), nil
		}
		err = tx.QueryRowContext(ctx,
			"UPDATE adventurers SET gold_pieces=gold_pieces+$1 WHERE id=$2 RETURNING gold_pieces",
			op.GoldEarned, op.AdventurerID,
		).Scan(&hero.Gold)
		if err != nil {
			return result{}, err
		}
		return response(200, struct {
			AdventurerID int32 `json:"adventurer_id"`
			GoldEarned   int64 `json:"gold_earned"`
			GoldPieces   int64 `json:"gold_pieces"`
		}{op.AdventurerID, op.GoldEarned, hero.Gold}), nil
	}

	total, code := purchase(item, hero, op.Quantity)
	if code != "" {
		return failure(code), nil
	}
	if err := checkUpdate(tx.ExecContext(ctx,
		"UPDATE adventurers SET gold_pieces=gold_pieces-$1 WHERE id=$2", total, op.AdventurerID,
	)); err != nil {
		return result{}, err
	}
	if err := checkUpdate(tx.ExecContext(ctx,
		"UPDATE items SET stock=stock-$1 WHERE id=$2", op.Quantity, op.ItemID,
	)); err != nil {
		return result{}, err
	}
	return response(200, struct {
		Status       string `json:"status"`
		AdventurerID int32  `json:"adventurer_id"`
		ItemID       int32  `json:"item_id"`
		Quantity     int32  `json:"quantity"`
		Total        int64  `json:"total_gp"`
	}{"paid", op.AdventurerID, op.ItemID, op.Quantity, total}), nil
}
