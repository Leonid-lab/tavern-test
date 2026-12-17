import { useCallback, useEffect, useRef, useState } from "react";
import { heroes, menu, newKey, restorePending, savePending, submit, type Pending } from "./api";
import { pricePreview } from "./pricing";

const messages: Record<string, string> = {
  out_of_stock: "На складе не хватает товара",
  cannot_read_magic: "Свитки может покупать только маг",
  not_enough_gold: "У героя не хватает золота. Можно сдать лут",
  idempotency_conflict: "Этот ключ уже использован для другой операции",
  balance_limit_exceeded: "Превышен допустимый баланс",
  adventurer_not_found: "Герой не найден",
  item_not_found: "Товар не найден",
  invalid_request: "Проверьте введённые данные",
};

function valid(value: string, max: number) {
  return /^\d+$/.test(value) && Number.isSafeInteger(Number(value)) &&
    Number(value) >= 1 && Number(value) <= max;
}

function useList<T extends { id: number }>(load: () => Promise<T[]>, initialId?: number) {
  const [rows, setRows] = useState<T[]>([]);
  const [id, select] = useState<number | null | undefined>(initialId);
  const [state, setState] = useState<"loading" | "ready" | "failed">("loading");
  const loading = useRef(false);

  const refresh = useCallback(async () => {
    if (loading.current) return;
    loading.current = true;
    setState("loading");
    try {
      const next = await load();
      setRows(next);
      select(current => {
        if (current === undefined) return next[0]?.id ?? null;
        return next.some(row => row.id === current) ? current : null;
      });
      setState("ready");
    } catch {
      setState("failed");
    } finally {
      loading.current = false;
    }
  }, [load]);

  useEffect(() => { void refresh(); }, [refresh]);
  return { rows, selected: rows.find(row => row.id === id), select, state, refresh };
}

export default function App() {
  const [pending, setPending] = useState(restorePending);
  const order = pending && "itemId" in pending ? pending : null;
  const customers = useList(heroes, pending?.heroId);
  const items = useList(menu, order?.itemId);
  const hero = customers.selected;
  const item = items.selected;
  const [quantity, setQuantity] = useState(String(order?.quantity ?? 1));
  const [loot, setLoot] = useState(pending && "gold" in pending ? String(pending.gold) : "1");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [receipt, setReceipt] = useState("");
  const lock = useRef(false);

  async function send(operation: Pending) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setReceipt("");
    setMessage("itemId" in operation ? "Покупаем…" : "Зачисляем…");
    const saved = savePending(operation);
    try {
      const result = await submit(operation);
      savePending(null);
      setPending(null);
      if (result.code !== undefined) {
        setMessage(messages[result.code] ?? "Операция отклонена");
        if (result.code === "out_of_stock" || result.code === "item_not_found") void items.refresh();
        if (result.code === "not_enough_gold" || result.code === "adventurer_not_found") void customers.refresh();
        return;
      }

      setMessage("");
      if (result.total !== undefined) {
        setReceipt(`Оплачено: ${result.total} gp`);
        void items.refresh();
      } else {
        setReceipt(`Лут зачислен. Баланс после операции: ${result.balance} gp`);
      }
      void customers.refresh();
    } catch {
      setPending(operation);
      setMessage(saved ? "" : "Хранилище вкладки недоступно. Повторите запрос до перезагрузки.");
    } finally {
      lock.current = false;
      setBusy(false);
    }
  }

  const preview = item && valid(quantity, 2147483647)
    ? pricePreview(item.price_gp, Number(quantity))
    : null;
  const heroReady = hero && customers.state === "ready";
  const lootValid = valid(loot, Number.MAX_SAFE_INTEGER);

  function buy() {
    if (!hero || !item || !preview) return;
    void send({
      key: newKey(),
      heroId: hero.id,
      itemId: item.id,
      quantity: Number(quantity),
      description: `Покупка: ${hero.name}, ${item.name}, ${quantity} шт.`,
    });
  }

  function deposit() {
    if (!hero || !lootValid) return;
    void send({
      key: newKey(),
      heroId: hero.id,
      gold: Number(loot),
      description: `Лут: ${hero.name}, ${loot} gp`,
    });
  }

  return (
    <main>
      <header>
        <span>Касса таверны</span>
        <h1>У Одноглазого Бехолдера</h1>
        <p>Припасы, золото и немного магии</p>
      </header>
      <div aria-live="polite" className="notice">
        {message}
        {receipt && <p>{receipt}</p>}
      </div>
      {pending && (
        <section>
          <p>{pending.description}</p>
          {!busy && <p>Результат неизвестен. Повторите запрос с прежними данными.</p>}
          <button disabled={busy || customers.state === "loading" || (!!order && items.state === "loading")}
            onClick={() => void send(pending)}>Повторить запрос</button>
        </section>
      )}

      <fieldset disabled={busy || !!pending}>
        <section>
          <h2>Герой</h2>
          {customers.state === "loading" && <p role="status">Загружаем героев…</p>}
          {customers.state === "failed" && (
            <p role="alert">
              Не удалось обновить баланс.{" "}
              <button onClick={customers.refresh}>Обновить героев</button>
            </p>
          )}
          <label>
            Выберите героя
            <select value={hero?.id ?? ""} onChange={e => {
              customers.select(Number(e.target.value));
              setReceipt("");
              setMessage("");
            }}>
              {customers.rows.map(h => <option key={h.id} value={h.id}>{h.name}</option>)}
            </select>
          </label>
          {hero && customers.state === "ready" && (
            <p>{hero.name} · {hero.character_class} · Баланс: <strong>{hero.gold_pieces} gp</strong></p>
          )}
        </section>

        <section>
          <h2>Меню</h2>
          {items.state === "loading" && <p role="status">Загружаем меню…</p>}
          {items.state === "failed" && (
            <p role="alert">
              Не удалось обновить остатки.{" "}
              <button onClick={items.refresh}>Обновить меню</button>
            </p>
          )}
          {items.state === "ready" && items.rows.length === 0 && <p>Склад пуст.</p>}
          {items.state === "ready" && items.rows.length > 0 && (
            <>
              {!item && <p role="status">Выберите товар для покупки.</p>}
              <div className="items">
                {items.rows.map(i => (
                  <label className="item" key={i.id}>
                    <input type="radio" name="item" checked={item?.id === i.id}
                      onChange={() => items.select(i.id)} />
                    <span>
                      <strong>{i.name}</strong><br />
                      {i.category} · {i.price_gp} gp · Остаток: {i.stock}
                    </span>
                  </label>
                ))}
              </div>
              <label>
                Количество
                <input type="number" min="1" max="2147483647" step="1"
                  value={quantity} onChange={e => setQuantity(e.target.value)} />
              </label>
              {preview && (
                <p>
                  К оплате: <strong>{preview.total} gp</strong>
                  {preview.discount > 0 && ` · скидка ${preview.discount}%`}
                </p>
              )}
              <button disabled={!heroReady || !preview} onClick={buy}>Купить</button>
            </>
          )}
        </section>

        <section>
          <h2>Сдать лут</h2>
          <label>
            Золотые монеты
            <input type="number" min="1" max={Number.MAX_SAFE_INTEGER} step="1"
              value={loot} onChange={e => setLoot(e.target.value)} />
          </label>
          <button disabled={!heroReady || !lootValid} onClick={deposit}>Зачислить</button>
        </section>
      </fieldset>
    </main>
  );
}
