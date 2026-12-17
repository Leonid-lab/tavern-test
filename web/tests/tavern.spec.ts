import { execFileSync } from "node:child_process";
import { expect, test, type APIRequestContext } from "@playwright/test";

const orders = "**/api/v1/orders";

test.beforeEach(() => {
  if (process.env.TEST_DATABASE_URL) {
    execFileSync("/tavern.test", ["-test.run", "^TestSeedMigration$"], { stdio: "inherit" });
  }
});

async function snapshot(request: APIRequestContext, hero: number, item: number) {
  const heroes = await request.get("/api/v1/adventurers");
  const menu = await request.get("/api/v1/menu");
  expect(heroes.ok()).toBeTruthy();
  expect(menu.ok()).toBeTruthy();
  const people: { id: number; gold_pieces: number }[] = await heroes.json();
  const items: { id: number; stock: number }[] = await menu.json();
  const customer = people.find(h => h.id === hero);
  if (!customer) throw new Error("Missing test hero");
  return { gold: customer.gold_pieces, stock: items.find(i => i.id === item)?.stock ?? 0 };
}

test("покупка обновляет баланс и остаток", async ({ page, request }) => {
  const before = await snapshot(request, 1, 1);
  await page.goto("/");
  await expect(page.getByText("Баланс:")).toContainText(`${before.gold} gp`);
  await page.getByLabel("Количество").fill("3");
  await expect(page.getByText("К оплате:")).toContainText("19 gp");
  await page.getByRole("button", { name: "Купить" }).click();
  await expect(page.getByText("Оплачено: 19 gp")).toBeVisible();
  await expect(page.getByText("Баланс:")).toContainText(`${before.gold - 19} gp`);
  await expect(page.getByText(/potion · 7 gp/)).toContainText(`Остаток: ${before.stock - 3}`);
  expect(await snapshot(request, 1, 1)).toEqual({ gold: before.gold - 19, stock: before.stock - 3 });
});

test("воин получает отказ при покупке свитка", async ({ page, request }) => {
  const before = await snapshot(request, 1, 2);
  await page.goto("/");
  await page.getByLabel(/Свиток Огненного шара/).check();
  const response = page.waitForResponse(orders);
  await page.getByRole("button", { name: "Купить" }).click();
  expect((await response).status()).toBe(403);
  await expect(page.getByText("Свитки может покупать только маг")).toBeVisible();
  expect(await snapshot(request, 1, 2)).toEqual(before);
  await page.reload();
  await expect(page.getByRole("button", { name: "Купить" })).toBeEnabled();
  await expect(page.getByRole("button", { name: "Повторить запрос" })).toHaveCount(0);
});

test("потерянный чек последнего факела восстанавливается без второго списания", async ({ page, request }) => {
  const before = await snapshot(request, 1, 3);
  const attempts: string[] = [];
  await page.route(orders, async route => {
    const req = route.request();
    attempts.push(`${req.method()} ${req.url()} ${req.postData()}`);
    if (attempts.length > 1) return route.continue();
    const response = await route.fetch();
    expect(response.status()).toBe(200);
    expect(await response.json()).toMatchObject({ status: "paid", total_gp: 4, item_id: 3 });
    await route.abort();
  });

  await page.goto("/");
  await page.getByLabel(/Факел/).check();
  await page.getByRole("button", { name: "Купить" }).click();
  await expect(page.getByText(/Результат неизвестен/)).toBeVisible();
  const after = { gold: before.gold - 4, stock: before.stock - 1 };
  expect(await snapshot(request, 1, 3)).toEqual(after);
  await page.reload();
  await expect(page.getByText(/Покупка: Бран, Факел/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Зачислить" })).toBeDisabled();
  await expect(page.getByRole("radio", { checked: true })).toHaveCount(0);
  expect(attempts).toHaveLength(1);
  await page.getByRole("button", { name: "Повторить запрос" }).click();
  await expect(page.getByText("Оплачено: 4 gp")).toBeVisible();
  await expect(page.getByText("Баланс:")).toContainText(`${after.gold} gp`);
  await expect(page.getByText("Выберите товар для покупки.")).toBeVisible();
  await expect(page.getByLabel(/Факел/)).toHaveCount(0);
  await expect(page.getByRole("radio", { checked: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Купить" })).toBeDisabled();
  await expect(page.getByRole("button", { name: "Повторить запрос" })).toHaveCount(0);
  expect(attempts).toHaveLength(2);
  expect(attempts[1]).toBe(attempts[0]);
  expect(await snapshot(request, 1, 3)).toEqual(after);

  await page.getByLabel(/Свиток Огненного шара/).check();
  await page.getByRole("button", { name: "Купить" }).click();
  await expect(page.getByText("Свитки может покупать только маг")).toBeVisible();
  await expect(page.getByText(/Оплачено/)).toHaveCount(0);
});

test("перезагрузка во время сдачи лута позволяет повторить запрос без второго зачисления", async ({ page, request }) => {
  const before = await snapshot(request, 2, 1);
  const attempts: string[] = [];
  await page.route("**/api/v1/adventurers/2/loot", async route => {
    attempts.push(route.request().postData() ?? "");
    if (attempts.length > 1) return route.continue();
    // Сервер зачисляет лут, но вкладка перезагрузится до получения ответа.
    await route.fetch();
  });

  await page.goto("/");
  await page.getByLabel("Выберите героя").selectOption("2");
  await page.getByLabel("Золотые монеты").fill("13");
  await page.getByRole("button", { name: "Зачислить" }).click();
  const after = { ...before, gold: before.gold + 13 };
  await expect.poll(() => snapshot(request, 2, 1)).toEqual(after);
  await page.reload();
  const retry = page.getByRole("button", { name: "Повторить запрос" });
  await expect(retry).toBeEnabled();
  await expect(page.getByLabel("Выберите героя")).toHaveValue("2");
  await expect(page.getByLabel("Золотые монеты")).toHaveValue("13");
  await expect(page.getByRole("button", { name: "Купить" })).toBeDisabled();
  expect(attempts).toHaveLength(1);
  await retry.click();
  await expect(page.getByText(/Лут зачислен/)).toContainText(`${after.gold} gp`);
  expect(attempts).toHaveLength(2);
  expect(attempts[1]).toBe(attempts[0]);
  expect(await snapshot(request, 2, 1)).toEqual(after);
  await page.reload();
  await expect(page.getByRole("button", { name: "Зачислить" })).toBeEnabled();
  await expect(retry).toHaveCount(0);
});

test("сбой меню сохраняет чек и не мешает зачислению лута", async ({ page, request }) => {
  const before = await snapshot(request, 2, 2);
  await page.goto("/");
  await page.getByLabel("Выберите героя").selectOption("2");
  await page.getByLabel(/Свиток Огненного шара/).check();
  let menuRequests = 0;
  let ordersSent = 0;
  page.on("request", req => {
    if (req.url().endsWith("/orders")) ordersSent++;
  });
  await page.route("**/api/v1/menu", route => {
    menuRequests++;
    return menuRequests === 1 ? route.abort() : route.continue();
  });
  await page.getByRole("button", { name: "Купить" }).click();
  await expect(page.getByText(/Не удалось обновить остатки/)).toBeVisible();
  await expect(page.getByText("Оплачено: 20 gp")).toBeVisible();
  await expect(page.getByText("Баланс:")).toContainText(`${before.gold - 20} gp`);
  await page.getByLabel("Золотые монеты").fill("10");
  await page.getByRole("button", { name: "Зачислить" }).click();
  await expect(page.getByText("Баланс:")).toContainText(`${before.gold - 10} gp`);
  expect(menuRequests).toBe(1);
  await page.getByRole("button", { name: "Обновить меню" }).click();
  await expect(page.getByLabel(/Свиток Огненного шара/)).toBeVisible();
  expect(ordersSent).toBe(1);
  expect(await snapshot(request, 2, 2)).toEqual({ gold: before.gold - 10, stock: before.stock - 1 });
});

test("после продажи последнего факела в другой кассе нужно выбрать товар заново", async ({ page, request }) => {
  await page.goto("/");
  await page.getByLabel(/Факел/).check();
  const sale = await request.post("/api/v1/orders", {
    data: { idempotency_key: "second-cashier", adventurer_id: 2, item_id: 3, quantity: 1 },
  });
  expect(sale.status()).toBe(200);
  const before = await snapshot(request, 1, 1);
  const buy = page.getByRole("button", { name: "Купить" });
  await buy.click();
  await expect(page.getByText("На складе не хватает товара")).toBeVisible();
  await expect(page.getByText("Выберите товар для покупки.")).toBeVisible();
  await expect(page.getByRole("radio", { checked: true })).toHaveCount(0);
  await expect(buy).toBeDisabled();
  await expect(page.getByText("К оплате:")).toHaveCount(0);
  expect(await snapshot(request, 1, 1)).toEqual(before);
  await page.getByLabel(/Зелье лечения/).check();
  await expect(buy).toBeEnabled();
});

test("при смене героя исчезают чужой чек и сообщение об отказе", async ({ page }) => {
  await page.goto("/");
  const hero = page.getByLabel("Выберите героя");
  const buy = page.getByRole("button", { name: "Купить" });
  await buy.click();
  await expect(page.getByText("Оплачено: 7 gp")).toBeVisible();
  await hero.selectOption("2");
  await expect(page.getByText(/Мира · wizard/)).toBeVisible();
  await expect(page.getByText(/Оплачено/)).toHaveCount(0);
  await hero.selectOption("1");
  await page.getByLabel(/Свиток Огненного шара/).check();
  await buy.click();
  const error = page.getByText("Свитки может покупать только маг");
  await expect(error).toBeVisible();
  await hero.selectOption("2");
  await expect(error).toHaveCount(0);
});
