package tavern

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Item struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Price    int32  `json:"price_gp"`
	Stock    int32  `json:"stock"`
}

type Adventurer struct {
	ID    int32  `json:"id"`
	Name  string `json:"name"`
	Class string `json:"character_class"`
	Gold  int64  `json:"gold_pieces"`
}

type result struct {
	status int
	body   []byte
}

func response(status int, v any) result {
	body, err := json.Marshal(v)
	if err != nil {
		log.Printf("encode response: %v", err)
		return result{500, []byte(`{"code":"internal_error"}`)}
	}
	return result{status, body}
}

func failure(code string) result {
	status := http.StatusBadRequest
	switch code {
	case "cannot_read_magic", "forbidden":
		status = http.StatusForbidden
	case "item_not_found", "adventurer_not_found", "not_found":
		status = http.StatusNotFound
	case "out_of_stock", "idempotency_conflict":
		status = http.StatusConflict
	case "method_not_allowed":
		status = http.StatusMethodNotAllowed
	case "internal_error":
		status = http.StatusInternalServerError
	}
	return response(status, map[string]string{"code": code})
}

func write(w http.ResponseWriter, res result) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(res.status)
	_, _ = w.Write(res.body)
}

func NewHandler(db *sql.DB, staticDir string) http.Handler {
	mux := http.NewServeMux()
	route := func(path, method string, handler func(*http.Request) (result, error)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != method && !(method == "GET" && r.Method == "HEAD") {
				allow := method
				if method == "GET" {
					allow = "GET, HEAD"
				}
				w.Header().Set("Allow", allow)
				write(w, failure("method_not_allowed"))
				return
			}
			if method == "POST" {
				if origin := r.Header.Get("Origin"); origin != "" {
					u, err := url.Parse(origin)
					if err != nil || !strings.EqualFold(u.Host, r.Host) || u.Scheme != "http" && u.Scheme != "https" {
						write(w, failure("forbidden"))
						return
					}
				}
				media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || media != "application/json" {
					write(w, failure("invalid_request"))
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, 65536)
			}
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			res, err := handler(r.WithContext(ctx))
			if err != nil {
				log.Printf("%s %s: %v", method, path, err)
				res = failure("internal_error")
			}
			write(w, res)
		})
	}

	route("/api/v1/menu", "GET", func(r *http.Request) (result, error) {
		rows, err := db.QueryContext(r.Context(), "SELECT id, name, category, price_gp, stock FROM items WHERE stock > 0 ORDER BY id")
		if err != nil {
			return result{}, err
		}
		defer rows.Close()
		items := []Item{}
		for rows.Next() {
			var item Item
			if err := rows.Scan(&item.ID, &item.Name, &item.Category, &item.Price, &item.Stock); err != nil {
				return result{}, err
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return result{}, err
		}
		return response(200, items), nil
	})

	route("/api/v1/adventurers", "GET", func(r *http.Request) (result, error) {
		rows, err := db.QueryContext(r.Context(), "SELECT id, name, character_class, gold_pieces FROM adventurers ORDER BY id")
		if err != nil {
			return result{}, err
		}
		defer rows.Close()
		heroes := []Adventurer{}
		for rows.Next() {
			var hero Adventurer
			if err := rows.Scan(&hero.ID, &hero.Name, &hero.Class, &hero.Gold); err != nil {
				return result{}, err
			}
			heroes = append(heroes, hero)
		}
		if err := rows.Err(); err != nil {
			return result{}, err
		}
		return response(200, heroes), nil
	})

	route("/api/v1/orders", "POST", func(r *http.Request) (result, error) {
		var in struct {
			Key          string `json:"idempotency_key"`
			AdventurerID int64  `json:"adventurer_id"`
			ItemID       int64  `json:"item_id"`
			Quantity     int64  `json:"quantity"`
		}
		if !decode(r, &in) || !validKey(in.Key) || !positiveInt32(in.AdventurerID) || !positiveInt32(in.ItemID) || !positiveInt32(in.Quantity) {
			return failure("invalid_request"), nil
		}
		return execute(r.Context(), db, in.Key, operation{
			Type: "order", AdventurerID: int32(in.AdventurerID), ItemID: int32(in.ItemID), Quantity: int32(in.Quantity),
		})
	})

	route("/api/v1/adventurers/{id}/loot", "POST", func(r *http.Request) (result, error) {
		var in struct {
			Key        string `json:"idempotency_key"`
			GoldEarned int64  `json:"gold_earned"`
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || !positiveInt32(id) || !decode(r, &in) || !validKey(in.Key) || in.GoldEarned < 1 {
			return failure("invalid_request"), nil
		}
		return execute(r.Context(), db, in.Key, operation{
			Type: "loot", AdventurerID: int32(id), GoldEarned: in.GoldEarned,
		})
	})

	missing := func(w http.ResponseWriter, _ *http.Request) { write(w, failure("not_found")) }
	mux.HandleFunc("/api", missing)
	mux.HandleFunc("/api/", missing)
	mux.Handle("/", http.FileServer(http.Dir(staticDir)))
	return mux
}

func positiveInt32(value int64) bool {
	return value > 0 && value <= math.MaxInt32
}

func decode(r *http.Request, dst any) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil || !utf8.Valid(body) {
		return false
	}

	// Both request formats are flat. Reject duplicates before decoding into a struct.
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for dec.More() {
		token, err := dec.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return false
		}
		name = strings.ToLower(name)
		if seen[name] {
			return false
		}
		seen[name] = true
		value, err := dec.Token()
		if _, nested := value.(json.Delim); err != nil || nested {
			return false
		}
	}

	dec = json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(&struct{}{}) == io.EOF
}

func validKey(key string) bool {
	return strings.TrimSpace(key) != "" && len(key) <= 256 && !strings.ContainsAny(key, "\x00\uFFFD")
}
