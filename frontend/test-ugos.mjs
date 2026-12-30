// Run with npm run test:ugos. Emulate only the host bridge and gateway, exercising the real SDK.
import { chromium, expect } from "@playwright/test";
import { test } from "node:test";
import { readFile } from "node:fs/promises";
import { resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const www = fileURLToPath(
  new URL("../bin/ugos/rootfs_common/www/", import.meta.url),
);
test("UGOS host authentication, storage and admin notifications", async (t) => {
  const browser = await chromium.launch({
    executablePath: process.env.DATABASS_CHROME,
  });
  t.after(() => browser.close());
  const page = await browser.newPage({
    viewport: { width: 1024, height: 700 },
  });
  let reject = false,
    posted = "",
    calls = 0;
  const headers = [];
  const state = {
    UGOS: true,
    Ready: true,
    Files: [
      {
        ID: "sample",
        Name: "示例库",
        DB: "db",
        Source: "example",
        Kind: "手动",
        At: "2026-12-01T00:00:00Z",
        Bytes: 7,
        Tables: 1,
      },
    ],
    Roots: ["/app/shared/archive"],
    Locations: [
      {
        ID: "",
        Name: "应用数据目录",
        Path: "/app/data",
        Used: 0,
        Free: 42,
        Trash: 0,
      },
    ],
    Sources: [
      {
        ID: "example",
        Name: "示例库",
        DB: "db",
        User: "user",
        Host: "localhost",
        Port: 3306,
      },
    ],
    Zone: "UTC",
  };
  await page.addInitScript(() => {
    window.showSaveFilePicker = () => {
      throw new Error("blocked iframe picker");
    };
    window.UgWebHost = { version: 1 };
    const session = crypto.randomUUID();
    let sequence = 0;
    window.flutter_inappwebview = {
      callHandler: async (method, req) => {
        if (method !== "invoke" || req.name !== "getThirdToken")
          throw Error("Unexpected bridge method");
        return {
          capId: req.capId,
          msg: "ok",
          code: 0,
          data: { third_token: "temporary-" + session + "-" + ++sequence },
        };
      },
    };
  });
  await page.route("**/*", async (route) => {
    const req = route.request(),
      url = new URL(req.url());
    if (url.origin === "https://desktop.invalid")
      return route.fulfill({
        contentType: "text/html",
        body: '<iframe width="990" height="650" src="https://app.invalid/"></iframe>',
      });
    if (url.origin !== "https://app.invalid") return route.abort();
    if (url.pathname === "/api/v1/workspace") {
      calls++;
      headers.push(req.headers());
      if (reject) return route.fulfill({ status: 403, body: "Denied" });
      if (url.searchParams.get("download") === "sample")
        return route.fulfill({
          body: "archive",
          contentType: "application/gzip",
        });
      if (req.method() === "POST") {
        const action = req.postDataJSON().Action;
        if (action === "previewJob") return route.fulfill({ json: [] });
        posted = action;
        return route.fulfill({ body: "ok" });
      }
      return route.fulfill({ json: state });
    }
    const path = resolve(
      www,
      "." + (url.pathname === "/" ? "/index.html" : url.pathname),
    );
    return path.startsWith(www.endsWith(sep) ? www : www + sep)
      ? route.fulfill({ path })
      : route.abort();
  });
  await page.goto("https://app.invalid/");
  await expect(
    page.getByRole("link", { name: "《隐私政策》" }),
  ).toHaveAttribute("href", "./privacy.html");
  expect(calls).toBe(0);
  await page.getByRole("button", { name: "同意并继续" }).click();
  await expect(page.locator("aside .policy-link")).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: "概览" })).toBeVisible();
  await expect(page.locator("input[type=password]")).toHaveCount(0);
  const nav = (name) =>
    page.locator("nav").getByRole("button", { name, exact: true }).click();
  await page.goto("https://desktop.invalid/");
  const app = page.frameLocator("iframe");
  const agree = app.getByRole("button", { name: "同意并继续" });
  await expect(agree.or(app.locator("aside"))).toBeVisible();
  if (await agree.isVisible()) await agree.click();
  await app
    .locator("aside")
    .getByRole("button", { name: "备份与同步" })
    .click();
  await app.locator("nav").getByRole("button", { name: "备份记录" }).click();
  const started = page.waitForEvent("download", { timeout: 5000 });
  await app.getByRole("button", { name: "下载", exact: true }).click();
  const download = await started;
  expect(download.suggestedFilename()).toBe("db-sample.sql.gz");
  expect(await download.failure()).toBeNull();
  expect(await readFile(await download.path(), "utf8")).toBe("archive");
  await page.goto("https://app.invalid/");
  await nav("设置");
  await expect(
    page.getByText("登记位置", { exact: true }).first(),
  ).toBeVisible();
  await page
    .locator("select")
    .first()
    .selectOption({ label: "/app/shared/archive" });
  await page.getByPlaceholder("例如：存档盘").fill("夜间");
  await page.getByRole("button", { name: "登记位置" }).click();
  await expect.poll(() => posted).toBe("addLocation");
  await nav("备份与同步");
  await page.getByRole("button", { name: "新建计划" }).first().click();
  await page.locator(".schema-picker input[type=checkbox]").first().check();
  await page.getByRole("button", { name: "下一步" }).click();
  await page.getByText("存储与通知").click();
  await expect(
    page.getByText("卸载应用会删除应用数据目录", { exact: false }),
  ).toBeVisible();
  await expect(
    page.getByRole("checkbox", { name: /管理员发送系统通知/ }),
  ).toBeVisible();
  await nav("设置");
  await nav("结果通知");
  await expect(page.getByText("Webhook", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "向管理员发送测试通知" }).click();
  await expect.poll(() => posted).toBe("testSystem");
  await expect(page.getByText("绿联通知中心已接收测试消息")).toBeVisible();
  await nav("存储位置");
  // Revoke only after navigation so the background refresh cannot remove the clicked button mid-action.
  reject = true;
  await expect(page.getByRole("alert")).toContainText("仅绿联 NAS 管理员", {
    timeout: 8500,
  });
  await expect(page.locator("aside")).toHaveCount(0);
  expect(calls).toBeGreaterThan(3);
  expect(new Set(headers.map((h) => h["ugreen-ttk"])).size).toBe(calls);
  for (const h of headers) {
    expect(h["ugreen-ttk"]).toMatch(/^temporary-/);
    expect(h["x-databass-request"]).toBe("1");
    expect(h.authorization).toBeUndefined();
  }
  expect(
    await page.evaluate(() => JSON.stringify([sessionStorage, localStorage])),
  ).not.toContain("temporary-");
});
