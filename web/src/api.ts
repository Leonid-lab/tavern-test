export type Hero = { id: number; name: string; character_class: string; gold_pieces: number };
export type Item = { id: number; name: string; category: string; price_gp: number; stock: number };
export type Pending = { path: string; body: string; description: string };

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

export async function submit(operation: Pending) {
  const response = await fetch(operation.path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: operation.body,
    signal: AbortSignal.timeout(15000),
  });
  const data: unknown = await response.json();
  if (record(data) && response.status < 500) {
    if (!response.ok && typeof data.code === "string") return { code: data.code };
    if (response.ok && operation.path === "/api/v1/orders") {
      if (data.status === "paid" && integer(data.total_gp)) return { total: data.total_gp };
    } else if (response.ok && integer(data.gold_pieces, 0)) {
      return { balance: data.gold_pieces };
    }
  }
  throw new Error("Результат операции неизвестен");
}
