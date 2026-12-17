package tavern

import "testing"

func TestTotalGP(t *testing.T) {
	for _, tc := range []struct {
		price, quantity int32
		want            int64
	}{{7, 2, 14}, {7, 3, 19}, {1, 3, 3}, {2147483647, 2147483647, 4150517412719178549}} {
		if got := totalGP(tc.price, tc.quantity); got != tc.want {
			t.Errorf("totalGP(%d,%d) = %d, want %d", tc.price, tc.quantity, got, tc.want)
		}
	}
}

func TestPurchase(t *testing.T) {
	for _, tc := range []struct {
		item     Item
		hero     Adventurer
		quantity int32
		total    int64
		code     string
	}{
		{Item{Category: "potion", Price: 7, Stock: 3}, Adventurer{Gold: 19}, 3, 19, ""},
		{Item{Category: "potion", Price: 7, Stock: 3}, Adventurer{Gold: 18}, 3, 0, "not_enough_gold"},
		{Item{Category: "scroll", Price: 20}, Adventurer{Class: "fighter"}, 1, 0, "out_of_stock"},
		{Item{Category: "scroll", Price: 20, Stock: 1}, Adventurer{Class: "fighter"}, 1, 0, "cannot_read_magic"},
		{Item{Category: "scroll", Price: 20, Stock: 1}, Adventurer{Class: "wizard", Gold: 20}, 1, 20, ""},
	} {
		total, code := purchase(tc.item, tc.hero, tc.quantity)
		if total != tc.total || code != tc.code {
			t.Errorf("%+v: got %d %q", tc, total, code)
		}
	}
}

func TestCreditLimit(t *testing.T) {
	if !canCredit(maxBalance-1, 1) || canCredit(maxBalance, 1) || canCredit(0, maxBalance+1) {
		t.Fatal("incorrect balance boundary")
	}
}
