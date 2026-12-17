export function pricePreview(price: number, quantity: number) {
  const discount = quantity >= 3 ? 10 : 0;
  const subtotal = BigInt(price) * BigInt(quantity);
  const total = subtotal - subtotal * BigInt(discount) / 100n;
  return { total: total.toString(), discount };
}
