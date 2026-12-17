export type Hero = { id: number; name: string; character_class: string; gold_pieces: number };
export type Item = { id: number; name: string; category: string; price_gp: number; stock: number };
export type Pending = { key: string; heroId: number; description: string } &
  ({ itemId: number; quantity: number } | { gold: number });

const pendingKey = "tavern.pending";

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function integer(value: unknown, min = 1): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= min;
}

async function list<T>(path: string, valid: (row: unknown) => row is T): Promise<T[]> {
  const response = await fetch(path, { signal: AbortSignal.timeout(10000) });
  if (!response.ok) throw new Error("Не удалось загрузить данные");
  const rows: unknown = await response.json();
  if (!Array.isArray(rows) || !rows.every(valid)) throw new Error("Некорректный список");
  return rows;
}

export function heroes() {
  return list("/api/v1/adventurers", (h): h is Hero =>
    record(h) && integer(h.id) && typeof h.name === "string" &&
    typeof h.character_class === "string" && integer(h.gold_pieces, 0)
  );
}

export function menu() {
  return list("/api/v1/menu", (i): i is Item =>
    record(i) && integer(i.id) && typeof i.name === "string" &&
    typeof i.category === "string" && integer(i.price_gp) && integer(i.stock)
  );
}

export function newKey() {
  if (crypto.randomUUID) return crypto.randomUUID();
  return Array.from(crypto.getRandomValues(new Uint8Array(16)),
    byte => byte.toString(16).padStart(2, "0")).join("");
}

export function restorePending(): Pending | null {
  try {
    const saved: unknown = JSON.parse(sessionStorage.getItem(pendingKey) ?? "null");
    if (!record(saved)) return null;
    const { key, heroId, description, itemId, quantity, gold } = saved;
    if (typeof key !== "string" || !key.trim() || !integer(heroId) || typeof description !== "string") {
      return null;
    }
    if (integer(itemId) && integer(quantity) && gold === undefined) {
      return { key, heroId, description, itemId, quantity };
    }
    if (integer(gold) && itemId === undefined && quantity === undefined) {
      return { key, heroId, description, gold };
    }
  } catch {
    return null;
  }
  return null;
}

export function savePending(operation: Pending | null) {
  try {
    if (operation) sessionStorage.setItem(pendingKey, JSON.stringify(operation));
    else sessionStorage.removeItem(pendingKey);
    return true;
  } catch {
    return false;
  }
}

export async function submit(operation: Pending) {
  const order = "itemId" in operation;
  const path = order ? "/api/v1/orders" : `/api/v1/adventurers/${operation.heroId}/loot`;
  const body = order
    ? { idempotency_key: operation.key, adventurer_id: operation.heroId, item_id: operation.itemId, quantity: operation.quantity }
    : { idempotency_key: operation.key, gold_earned: operation.gold };
  const response = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal: AbortSignal.timeout(15000),
  });
  const data: unknown = await response.json();
  if (record(data) && response.status < 500) {
    if (!response.ok && typeof data.code === "string") return { code: data.code };
    if (response.ok && order) {
      if (data.status === "paid" && integer(data.total_gp)) return { total: data.total_gp };
    } else if (response.ok && integer(data.gold_pieces, 0)) {
      return { balance: data.gold_pieces };
    }
  }
  throw new Error("Результат операции неизвестен");
}
