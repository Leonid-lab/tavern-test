package tavern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const orders = "/api/v1/orders"
const loot = "/api/v1/adventurers/1/loot"

type request struct{ path, body string }

func order(key string, hero, item, quantity int) request {
	return request{orders, fmt.Sprintf(`{"idempotency_key":%q,"adventurer_id":%d,"item_id":%d,"quantity":%d}`, key, hero, item, quantity)}
}

func (q request) send(ctx context.Context, handler http.Handler) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, "POST", q.path, strings.NewReader(q.body))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct {
		Code   string
		Status string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != status || body.Code != code {
		t.Fatalf("want %d %q, got %d %s", status, code, rec.Code, rec.Body)
	}
	if status == 200 && body.Status != "paid" && !strings.Contains(rec.Body.String(), `"gold_earned"`) {
		t.Fatalf("missing receipt: %s", rec.Body)
	}
}

func execSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}

func state(t *testing.T, db *sql.DB, bran, mira, potions, scrolls, torches, operations int64) {
	t.Helper()
	var got [6]int64
	err := db.QueryRowContext(t.Context(), `
 SELECT (SELECT gold_pieces FROM adventurers WHERE id=1),
        (SELECT gold_pieces FROM adventurers WHERE id=2),
        (SELECT stock FROM items WHERE id=1),
        (SELECT stock FROM items WHERE id=2),
        (SELECT stock FROM items WHERE id=3),
        (SELECT count(*) FROM operations)`).Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5])
	if err != nil {
		t.Fatal(err)
	}
	want := [6]int64{bran, mira, potions, scrolls, torches, operations}
	if got != want {
		t.Fatalf("balances, stocks and operation count: got %v, want %v", got, want)
	}
}

func race(t *testing.T, db *sql.DB, handler http.Handler, lock string, first, second request) [2]*httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var holder int
	if err := tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, lock); err != nil {
		t.Fatal(err)
	}

	var replies [2]*httptest.ResponseRecorder
	done := make(chan int, 2)
	for i, q := range []request{first, second} {
		go func() {
			replies[i] = q.send(ctx, handler)
			done <- i
		}()
	}

	// A duplicate can wait on the first insert, which in turn waits on the holder.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		err = db.QueryRowContext(ctx, `
			WITH RECURSIVE blocked(pid) AS (
				SELECT $1::integer
				UNION
				SELECT a.pid
				FROM pg_stat_activity a
				JOIN blocked b ON b.pid = ANY(pg_blocking_pids(a.pid))
				WHERE a.datname = current_database() AND a.wait_event_type = 'Lock'
			)
			SELECT count(*) FROM blocked WHERE pid <> $1`, holder).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting == 2 {
			break
		}
		select {
		case i := <-done:
			t.Fatalf("request %d completed before both sessions blocked: %s", i, replies[i].Body)
		case <-ctx.Done():
			t.Fatalf("only %d sessions blocked: %v", waiting, ctx.Err())
		case <-ticker.C:
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	return replies
}

const migrations = "../../migrations"

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(6)
	var name string
	if err := db.QueryRowContext(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "tavern_test" {
		t.Fatalf("refusing to modify database %q", name)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, migrations); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSeedMigration(t *testing.T) {
	db := testDB(t)
	execSQL(t, db, "TRUNCATE operations")
	if err := goose.Down(db, migrations); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, migrations); err != nil {
		t.Fatal(err)
	}
	state(t, db, 50, 100, 5, 2, 1, 0)
}

func TestIntegrationOperations(t *testing.T) {
	db := testDB(t)
	handler := NewHandler(db, "")
	reset := func(t *testing.T) {
		t.Helper()
		execSQL(t, db, `TRUNCATE operations, items, adventurers;
   INSERT INTO adventurers VALUES (1,'Bran','fighter',50),(2,'Mira','wizard',100);
   INSERT INTO items VALUES (1,'Potion','potion',7,5),(2,'Scroll','scroll',20,2),(3,'Torch','gear',4,1)`)
	}
	credit := request{loot, `{"idempotency_key":"earn","gold_earned":10}`}
	t.Run("exact price and saved refusal", func(t *testing.T) {
		reset(t)
		execSQL(t, db, "UPDATE adventurers SET gold_pieces=18 WHERE id=1")
		buy := order("buy", 1, 1, 3)
		refused := buy.send(t.Context(), handler)
		expect(t, refused, 400, "not_enough_gold")
		state(t, db, 18, 100, 5, 2, 1, 1)
		expect(t, request{loot, `{"idempotency_key":"one","gold_earned":1}`}.send(t.Context(), handler), 200, "")
		expect(t, buy.send(t.Context(), handler), 400, "not_enough_gold")
		paid := order("retry", 1, 1, 3).send(t.Context(), handler)
		expect(t, paid, 200, "")
		if !strings.Contains(paid.Body.String(), `"total_gp":19`) {
			t.Fatal(paid.Body)
		}
		state(t, db, 0, 100, 2, 2, 1, 3)
	})

	t.Run("last item replay and global key", func(t *testing.T) {
		reset(t)
		paid := order("torch", 1, 3, 1).send(t.Context(), handler)
		expect(t, paid, 200, "")
		expect(t, order("other", 1, 3, 1).send(t.Context(), handler), 409, "out_of_stock")
		expect(t, order("torch", 1, 3, 2).send(t.Context(), handler), 409, "idempotency_conflict")
		expect(t, request{loot, `{"idempotency_key":"torch","gold_earned":10}`}.send(t.Context(), handler), 409, "idempotency_conflict")
		again := request{orders, `{"quantity":1, "item_id":3, "idempotency_key":"torch", "adventurer_id":1}`}.send(t.Context(), handler)
		expect(t, again, 200, "")
		if again.Body.String() != paid.Body.String() {
			t.Fatal("receipt changed")
		}
		state(t, db, 46, 100, 5, 2, 0, 2)
		if err := goose.Down(db, migrations); err == nil || !strings.Contains(err.Error(), "Cannot remove seed data") {
			t.Fatalf("unguarded migration: %v", err)
		}
		state(t, db, 46, 100, 5, 2, 0, 2)
	})
	t.Run("loot receipt survives spending", func(t *testing.T) {
		reset(t)
		first := credit.send(t.Context(), handler)
		expect(t, first, 200, "")
		expect(t, order("buy", 1, 1, 1).send(t.Context(), handler), 200, "")
		expect(t, request{"/api/v1/adventurers/2/loot", credit.body}.send(t.Context(), handler), 409, "idempotency_conflict")
		replay := credit.send(t.Context(), handler)
		expect(t, replay, 200, "")
		if first.Body.String() != replay.Body.String() {
			t.Fatal("balance snapshot changed")
		}
		state(t, db, 53, 100, 4, 2, 1, 2)
	})

	t.Run("scroll priority and wizard", func(t *testing.T) {
		reset(t)
		execSQL(t, db, "UPDATE adventurers SET gold_pieces=0 WHERE id=1")
		expect(t, order("empty", 1, 2, 3).send(t.Context(), handler), 409, "out_of_stock")
		expect(t, order("denied", 1, 2, 1).send(t.Context(), handler), 403, "cannot_read_magic")
		expect(t, order("wizard", 2, 2, 1).send(t.Context(), handler), 200, "")
		state(t, db, 0, 80, 5, 1, 1, 3)
	})

	t.Run("invalid bodies never reserve a key", func(t *testing.T) {
		reset(t)
		for _, q := range []request{
			{loot, credit.body + strings.Repeat(" ", 65536-len(credit.body)) + "{}"},
			{loot, credit.body + "{}"},
			{loot, `{"idempotency_key":"dup","gold_earned":1,"gold_earned":8}`},
			{loot, `{"idempotency_key":"one","idempotency_key":"two","gold_earned":2}`},
			{loot, `{"idempotency_key":"dup","gold_earned":1,"GOLD_EARNED":8}`},
			{loot, `{"idempotency_key":"dup","gold_earned":1,"gold_\u0065arned":8}`},
			{orders, `{"idempotency_key":"dup","adventurer_id":1,"item_id":1,"quantity":1,"quantity":2}`},
			{loot, `{"idempotency_key":"k\ud800","gold_earned":1}`},
			{loot, `{"idempotency_key":"k\ud801","gold_earned":1}`},
			{loot, `{"idempotency_key":"k\udfff","gold_earned":1}`},
			{loot, `{"idempotency_key":"k` + "\xff" + `","gold_earned":1}`},
			{loot, `{"idempotency_key":"overflow","gold_earned":9223372036854775808}`},
			{loot, `{"idempotency_key":"a\u0000b","gold_earned":1}`},
			{loot, `{"idempotency_key":" ","gold_earned":1}`},
			{loot, `{"gold_earned":1}`},
			{loot, `{"idempotency_key":"bad","gold_earned":1,"item_id":0}`},
			{orders, `{"idempotency_key":"bad","adventurer_id":1,"item_id":1,"quantity":1,"gold_earned":0}`},
		} {
			expect(t, q.send(t.Context(), handler), 400, "invalid_request")
		}
		for _, value := range []string{"0", "-1", "1.5", "2147483648", "NaN", "Infinity"} {
			q := request{orders, fmt.Sprintf(`{"idempotency_key":"bad","adventurer_id":1,"item_id":1,"quantity":%s}`, value)}
			expect(t, q.send(t.Context(), handler), 400, "invalid_request")
		}
		for _, tc := range []struct {
			method, path, media, origin string
			status                      int
			code                        string
		}{
			{"POST", loot, "text/plain", "", 400, "invalid_request"},
			{"POST", loot, "application/json", "https://other.invalid", 403, "forbidden"},
			{"POST", "/api/v1/menu", "application/json", "", 405, "method_not_allowed"},
			{"POST", "/api/v1/adventurers", "application/json", "", 405, "method_not_allowed"},
			{"GET", "/api/v1/missing", "", "", 404, "not_found"},
		} {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(credit.body))
			r.Header.Set("Content-Type", tc.media)
			r.Header.Set("Origin", tc.origin)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			expect(t, rec, tc.status, tc.code)
			if tc.status == 405 && rec.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("%s: unexpected Allow %q", tc.path, rec.Header().Get("Allow"))
			}
		}
		state(t, db, 50, 100, 5, 2, 1, 0)
	})

	t.Run("valid surrogate pair and UTF-8 share a key", func(t *testing.T) {
		reset(t)
		first := request{loot, `{"idempotency_key":"k\ud83d\udcb0","gold_earned":10}`}
		retry := request{loot, `{"idempotency_key":"k💰","gold_earned":10}`}
		expect(t, first.send(t.Context(), handler), 200, "")
		expect(t, retry.send(t.Context(), handler), 200, "")
		state(t, db, 60, 100, 5, 2, 1, 1)
	})

	t.Run("balance limit and missing resources", func(t *testing.T) {
		reset(t)
		expect(t, request{loot, `{"idempotency_key":"large","gold_earned":9007199254740992}`}.send(t.Context(), handler), 400, "balance_limit_exceeded")
		expect(t, order("absent", 1, 99, 1).send(t.Context(), handler), 404, "item_not_found")
		expect(t, order("missing", 99, 1, 1).send(t.Context(), handler), 404, "adventurer_not_found")
		state(t, db, 50, 100, 5, 2, 1, 3)
		execSQL(t, db, "UPDATE items SET stock=0")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/menu", nil))
		if rec.Code != 200 || rec.Body.String() != "[]" {
			t.Fatal(rec.Body)
		}
	})

	t.Run("stock write failure rolls back gold and key", func(t *testing.T) {
		reset(t)
		execSQL(t, db, "ALTER TABLE items ADD CONSTRAINT reject_stock_change CHECK (stock <> 4)")
		buy := order("rollback", 1, 1, 1)
		failed := buy.send(t.Context(), handler)
		execSQL(t, db, "ALTER TABLE items DROP CONSTRAINT reject_stock_change")
		expect(t, failed, 500, "internal_error")
		state(t, db, 50, 100, 5, 2, 1, 0)
		expect(t, buy.send(t.Context(), handler), 200, "")
		state(t, db, 43, 100, 4, 2, 1, 1)
	})

	const heroLock = "SELECT id FROM adventurers WHERE id=1 FOR UPDATE"
	const potionLock = "SELECT id FROM items WHERE id=1 FOR UPDATE"
	t.Run("last torch", func(t *testing.T) {
		reset(t)
		pair := race(t, db, handler, "SELECT id FROM items WHERE id=3 FOR UPDATE", order("a", 1, 3, 1), order("b", 2, 3, 1))
		winner := 0
		if pair[1].Code == 200 {
			winner = 1
		}
		expect(t, pair[winner], 200, "")
		expect(t, pair[1-winner], 409, "out_of_stock")
		if winner == 0 {
			state(t, db, 46, 100, 5, 2, 0, 2)
		} else {
			state(t, db, 50, 96, 5, 2, 0, 2)
		}
	})

	t.Run("same wallet", func(t *testing.T) {
		reset(t)
		execSQL(t, db, "UPDATE adventurers SET gold_pieces=10 WHERE id=1; UPDATE items SET price_gp=7 WHERE id=3")
		pair := race(t, db, handler, heroLock, order("a", 1, 1, 1), order("b", 1, 3, 1))
		winner := 0
		if pair[1].Code == 200 {
			winner = 1
		}
		expect(t, pair[winner], 200, "")
		expect(t, pair[1-winner], 400, "not_enough_gold")
		if winner == 0 {
			state(t, db, 3, 100, 4, 2, 1, 2)
		} else {
			state(t, db, 3, 100, 5, 2, 0, 2)
		}
	})

	for _, tc := range []struct {
		name, lock  string
		q           request
		gold, stock int64
	}{
		{"duplicate purchase", potionLock, order("same", 1, 1, 1), 43, 4},
		{"duplicate loot", heroLock, credit, 60, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reset(t)
			pair := race(t, db, handler, tc.lock, tc.q, tc.q)
			for _, rec := range pair {
				expect(t, rec, 200, "")
			}
			if pair[0].Body.String() != pair[1].Body.String() {
				t.Fatal("different responses")
			}
			state(t, db, tc.gold, 100, tc.stock, 2, 1, 1)
		})
	}

	t.Run("loot during purchase", func(t *testing.T) {
		reset(t)
		pair := race(t, db, handler, heroLock, order("buy", 1, 1, 1), credit)
		for _, rec := range pair {
			expect(t, rec, 200, "")
		}
		state(t, db, 53, 100, 4, 2, 1, 2)
	})
}
