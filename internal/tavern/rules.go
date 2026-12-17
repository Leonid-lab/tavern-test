package tavern

const maxBalance int64 = 1<<53 - 1

func totalGP(price, quantity int32) int64 {
	subtotal := int64(price) * int64(quantity)
	if quantity >= 3 {
		return subtotal - subtotal/10
	}
	return subtotal
}

func purchase(item Item, hero Adventurer, quantity int32) (int64, string) {
	if item.Stock < quantity {
		return 0, "out_of_stock"
	}
	if item.Category == "scroll" && hero.Class != "wizard" {
		return 0, "cannot_read_magic"
	}
	total := totalGP(item.Price, quantity)
	if hero.Gold < total {
		return 0, "not_enough_gold"
	}
	return total, ""
}

func canCredit(balance, earned int64) bool {
	return earned > 0 && earned <= maxBalance-balance
}
