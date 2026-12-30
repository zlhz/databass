import { randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
test.use({ launchOptions: { executablePath: process.env.DATABASS_CHROME } });
test("login, sources, restore guard and schedule", async ({ page }) => {
  await page.goto("http://127.0.0.1:18737");
  await expect(page).toHaveTitle("数据酷 · databass");
  const repo = page.getByRole("link", { name: "GitHub 开源" });
  await expect(repo).toHaveAttribute(
    "href",
    "https://github.com/zlhz/databass",
  );
  await expect(repo).toHaveAttribute("rel", "noopener noreferrer");
  await expect(repo).toHaveAttribute("target", "_blank");
  await expect(page.getByText("MIT 许可证", { exact: false })).toBeVisible();
  await expect(page.locator("h1.brand")).toContainText("数据酷");
  await expect(page.locator("h1.brand [lang=en]")).toHaveText("databass");
  const pass = randomUUID();
  await page.getByPlaceholder("管理员密码").fill(pass);
  await page.getByPlaceholder("再次输入密码").fill(pass);
  await page.getByText("设置密码并进入").click();
  await expect(page.getByRole("heading", { name: "概览" })).toBeVisible();
  await expect(page.locator("aside .brand")).toContainText("数据酷");
  await expect(page.locator("aside .brand [lang=en]")).toHaveText("databass");
  await page.getByRole("button", { name: "添加连接", exact: true }).click();
  await expect(page.getByText("CA 证书（PEM）")).toBeVisible();
  const host = page.getByPlaceholder("db.example.com");
  await host.fill("jdbc:mysql://db.example.com:3307/sample_db?useSSL=false");
  await host.blur();
  await expect(host).toHaveValue("db.example.com");
  await expect(page.getByLabel("端口", { exact: true })).toHaveValue("3307");
  await expect(page.getByPlaceholder("例如：orders")).toHaveValue("sample_db");
  await expect(page.getByLabel("TLS 连接方式")).toHaveValue("VERIFY_IDENTITY");
  await host.fill("jdbc:mysql://db.example.com:3307/other_db");
  await page.getByRole("button", { name: "连接并列出数据库" }).click();
  await expect(page.getByText(/连接串与当前数据库名不一致/)).toBeVisible();
  await expect(page.getByPlaceholder("例如：orders")).toHaveValue("sample_db");
  await page.getByRole("button", { name: "备份与同步", exact: true }).click();
  await page.getByText("恢复备份", { exact: true }).click();
  await expect(page.getByText("确认恢复")).toBeDisabled();
  await page.getByRole("button", { name: "备份与同步", exact: true }).click();
  await expect(page.getByText("请先连接要备份的数据库。")).toBeVisible();
  await expect(page.getByText("保存计划")).toHaveCount(0);
  await page.getByRole("button", { name: "添加连接" }).click();
  await expect(page.getByRole("checkbox")).not.toBeChecked();
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await expect(page.getByText("还没有数据库连接")).toBeVisible();
  // 没有连接时仅通过接口验证关闭计划和执行时间的持久化。
  const sessionKey = await page.evaluate(() =>
    sessionStorage.getItem("databass"),
  );
  const response = await page.request.post("http://127.0.0.1:18737/api", {
    headers: { Authorization: "Bearer " + sessionKey },
    data: { Action: "plan", ID: "", Clock: "05:15" },
  });
  expect(response.ok()).toBeTruthy();
  await page.reload();
  const state = await page.request.get("http://127.0.0.1:18737/api", {
    headers: { Authorization: "Bearer " + sessionKey },
  });
  expect((await state.json()).Clock).toBe("05:15");
  await page.getByRole("button", { name: "设置", exact: true }).click();
  await page.getByText("操作日志", { exact: true }).click();
  const latestLog = page.locator("main .entry").first();
  await expect(latestLog).toBeVisible();
  await expect(latestLog).toContainText("关闭定时备份");
  await expect(latestLog.locator("em")).toHaveText("成功");
  for (const width of [1280, 960, 810, 390, 320, 390]) {
    await page.setViewportSize({ width, height: 820 });
    const navigation = page.getByRole("navigation", { name: "主导航" });
    await expect(navigation.getByRole("button")).toHaveCount(4);
    if (width <= 990) {
      await expect(navigation).toHaveCSS("position", "fixed");
      const box = await navigation.boundingBox();
      expect(Math.round(box!.y + box!.height)).toBe(820);
    }
    await expect(repo).toBeVisible();
    await expect(repo).toHaveAttribute(
      "href",
      "https://github.com/zlhz/databass",
    );
    if (width > 990)
      await expect(page.locator("aside .brand [lang=en]")).toBeVisible();
    expect(
      await page
        .locator("aside")
        .evaluate((el) => el.scrollWidth <= el.clientWidth),
    ).toBe(true);
  }
  await page.getByRole("button", { name: "概览" }).click();
  await expect(page.getByText("暂无备份记录")).toBeVisible();
  expect(
    await page
      .locator("aside")
      .evaluate((el) => el.scrollWidth <= el.clientWidth),
  ).toBe(true);
  await page.getByRole("button", { name: "备份与同步", exact: true }).click();
  await expect(page.getByText("请先连接要备份的数据库。")).toBeVisible();
  expect(
    await page.evaluate(() => document.body.scrollWidth),
  ).toBeLessThanOrEqual(390);
  const revoked = page.waitForResponse("**/auth");
  await page.getByRole("button", { name: "设置", exact: true }).click();
  await page.locator(".logout:visible").click();
  expect((await revoked).status()).toBe(204);
  expect(
    (
      await page.request.get("http://127.0.0.1:18737/api", {
        headers: { Authorization: "Bearer " + sessionKey },
      })
    ).status(),
  ).toBe(401);
  await page.getByPlaceholder("管理员密码").fill(pass);
  await page.getByText("进入工作空间").click();
  await expect(page.locator(".main-nav")).toBeVisible();
});

test.describe("模拟数据", () => {
  test.beforeEach(async ({ page }) => {
    await page.route("**/auth", (route) =>
      route.fulfill({
        json:
          route.request().method() === "GET"
            ? { setup: false, local: true, legacy: false }
            : { token: "demo" },
      }),
    );
  });
  test("发现并勾选多个库，按实例配对后授权单向备份", async ({ page }) => {
    const names = ["orders", "catalog"];
    const Sources = names.map((DB, i) => ({
      DB,
      ID: "b" + i,
      UUID: "b",
      User: "writer",
      Host: "b.example.com",
      Port: 3306,
      Name: "NAS",
      AllowOverwrite: true,
    }));
    let plan: any;
    let preview: any;
    await page.route("**/api", async (route) => {
      const req = route.request();
      if (req.method() === "GET")
        return route.fulfill({
          json: { Sources, Ready: true, Locations: [{ ID: "", Name: "默认" }] },
        });
      const body = req.postDataJSON();
      if (body.Action === "discover")
        return route.fulfill({ json: { UUID: "a", Databases: names } });
      if (body.Action === "addDatabases")
        Sources.push(
          ...body.IDs.map((DB: string, i: number) => ({
            DB,
            ID: "a" + i,
            UUID: "a",
            User: "reader",
            Host: "a.example.com",
            Port: 3306,
            Name: "Cloud",
            AllowOverwrite: false,
          })),
        );
      if (body.Action === "previewJob") {
        preview = body.Job;
        return route.fulfill({ json: [] });
      }
      if (body.Action === "saveJob") plan = body;
      return route.fulfill({ body: "ok" });
    });
    const click = (name: string) =>
      page.getByRole("button", { name, exact: true }).first().click();
    await page.goto("http://127.0.0.1:18737");
    await page.getByPlaceholder("管理员密码").fill("demo");
    await click("进入工作空间");
    await click("数据库");
    await click("添加连接");
    await page.getByPlaceholder("db.example.com").fill("a.example.com");
    await page.getByLabel("用户名", { exact: true }).fill("reader");
    await page.getByLabel("密码", { exact: true }).fill("demo");
    await click("连接并列出数据库");
    await click("全选可用库");
    await click("保存所选数据库");
    await expect(page.locator(".connection")).toHaveCount(4);
    await expect(page.locator(".instance")).toHaveCount(2);
    await expect(page.locator(".schema-check input")).toHaveCount(4);
    const cloud = page.locator(".instance").nth(1);
    await cloud.getByRole("button", { name: "添加 Schema" }).click();
    await expect(
      page.locator("dialog[open] input:checked:disabled"),
    ).toHaveCount(2);
    await page
      .locator("dialog[open]")
      .getByRole("button", { name: "取消", exact: true })
      .click();
    await cloud.getByRole("button", { name: /全选本组/ }).click();
    await click("备份所选");
    await expect(
      page.locator("dialog[open] .schema-picker input:checked"),
    ).toHaveCount(2);
    await page
      .locator("dialog[open]")
      .getByRole("button", { name: "取消", exact: true })
      .click();
    await click("定时备份所选");
    await expect(page.getByText("已选 2 个库", { exact: true })).toBeVisible();
    await click("保存计划");
    await expect.poll(() => plan?.IDs).toEqual(["a0", "a1"]);
    await click("数据库");

    await page
      .getByPlaceholder("搜索实例、地址或 Schema")
      .fill("a.example.com:3306 / orders");
    await expect(page.locator(".connection")).toHaveCount(1);
    await page
      .locator(".connection")
      .getByRole("button", { name: "同步", exact: true })
      .click();
    await expect(page.getByLabel("写入规则")).toHaveValue("0");
    await page.getByLabel("目标实例 B").selectOption({ index: 1 });
    await expect
      .poll(() => preview)
      .toMatchObject({ Source: "a0", Target: "b0", EmptyOnly: true });
    await page.setViewportSize({ width: 390, height: 844 });
    await expect
      .poll(() => page.evaluate(() => document.documentElement.scrollWidth))
      .toBeLessThanOrEqual(390);
    await click("复核并授权");
    const review = page.locator("dialog[open]");
    const check = review.getByRole("checkbox", {
      name: "Cloud → NAS",
      exact: true,
    });
    await expect(review).not.toContainText("example.com");
    await expect(review).not.toContainText("3306");
    await expect(check).toHaveCSS("width", "22px");
    await expect(check).toHaveCSS("height", "22px");
    await review.getByText("Cloud → NAS", { exact: true }).click();
    await expect(check).toBeChecked();
    await expect(
      page.getByRole("button", { name: "确认仅写空库" }),
    ).toBeEnabled();
    await page
      .locator("dialog[open]")
      .getByRole("button", { name: "取消", exact: true })
      .click();
    await page.setViewportSize({ width: 1280, height: 850 });
    await click("备份到文件");
    await expect(page.getByText("目标写入规则")).toHaveCount(0);
    await expect(page.locator(".pick-again")).toContainText("orders");
    await expect
      .poll(() => preview)
      .toMatchObject({ Source: "a0", Target: "", EmptyOnly: false });
    await click("同步到数据库");
    await page.getByLabel("写入规则").selectOption("2");
    await page.getByLabel("写入规则").selectOption("1");
    await expect(page.getByLabel("目标实例 B")).toHaveValue("");
    await page.getByLabel("归档方式").selectOption({ index: 1 });
    await page.getByText("调整来源与方向").click();
    const lists = page.locator("form select");
    await lists.first().selectOption({ index: 2 });
    await lists.nth(1).selectOption({ index: 1 });
    for (const db of names)
      await page.getByRole("checkbox", { name: db, exact: true }).check();
    await click("复核并授权");
    const save = page.getByRole("button", { name: "确认覆盖" });
    await expect(save).toBeDisabled();
    for (const db of names)
      await review
        .getByRole("checkbox", { name: "Cloud → NAS · " + db, exact: true })
        .check();
    await save.click();
    await expect
      .poll(() => plan?.Job)
      .toMatchObject({ Incremental: true, ProtectChanges: true });
    await expect
      .poll(() => plan?.Pairs)
      .toEqual(
        names.map((Confirm, i) => ({
          Source: "a" + i,
          Target: "b" + i,
          Confirm,
        })),
      );
  });
  test("回退仅允许原目标、异常文件不可恢复、恢复选择可清空", async ({
    page,
  }) => {
    const db = (id: string) => ({
      ID: id,
      Name: id,
      AllowOverwrite: true,
      UUID: "instance",
      User: "report",
      Host: "localhost",
      DB: id,
      Port: 3306,
    });
    const sample = {
      At: "2026-01-02T03:00:00Z",
      Name: "示例",
      DB: "warehouse",
      Kind: "回退",
      Source: "warehouse",
      UUID: "instance",
      Bytes: 1024,
      Tables: 0,
    };
    await page.route("**/api", (route) =>
      route.fulfill({
        json: {
          Ready: true,
          Busy: false,
          Sources: [db("orders"), db("warehouse")],
          Files: [
            { ...sample, ID: "b1", Unavailable: true },
            { ...sample, ID: "b2" },
          ],
        },
      }),
    );
    await page.goto("http://127.0.0.1:18737");
    await expect(page.locator("img.logo")).toHaveJSProperty("complete", true);
    expect(
      await page
        .locator("img.logo")
        .evaluate((img) => (img as HTMLImageElement).naturalWidth),
    ).toBeGreaterThan(0);
    await page.locator("input").fill("fictional");
    await page.getByText("进入工作空间").click();
    await expect(page.getByText("文件异常")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "恢复", exact: true }).first(),
    ).toBeDisabled();
    await page
      .getByRole("button", { name: "恢复", exact: true })
      .last()
      .click();
    await expect(page.getByText(/这份回退备份为空/)).toBeVisible();
    const target = page.locator("select").nth(1);
    await expect(target).toHaveValue("warehouse");
    await expect(target).toBeDisabled();
    await page.getByPlaceholder("请输入目标库名").fill("orders");
    await expect(page.getByText("确认恢复")).toBeDisabled();
    await page.getByPlaceholder("请输入目标库名").fill("warehouse");
    await expect(page.getByText("确认恢复")).toBeEnabled();
    await page.locator("select").first().selectOption("");
    await expect(page.getByText("确认恢复")).toBeDisabled();
    await expect(page.getByPlaceholder("请输入目标库名")).toHaveValue("");
  });
  test("退出后忽略迟到的刷新响应", async ({ page }) => {
    await page.clock.install();
    let waiting = false,
      release!: () => void;
    const paused = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/api", async (route) => {
      if (waiting) await paused;
      await route.fulfill({ json: { Ready: true, Files: [], Sources: [] } });
    });
    await page.goto("http://127.0.0.1:18737");
    await page.getByPlaceholder("管理员密码").fill("fake");
    await page.getByText("进入工作空间").click();
    await expect(page.getByText("退出工作空间")).toBeVisible();
    waiting = true;
    const pending = page.waitForRequest("**/api");
    await page.clock.fastForward(16000);
    await pending;
    await page.getByText("退出工作空间").click();
    const done = page.waitForResponse("**/api");
    release();
    await done;
    await page.clock.runFor(200);
    await expect(page.getByText("进入工作空间")).toBeVisible();
    expect(
      await page.evaluate(() => sessionStorage.getItem("databass")),
    ).toBeNull();
  });

  test("连接用途可切换，恢复须明确选择不同的数据库", async ({ page }) => {
    const button = (name: string) =>
      page.getByRole("button", { name, exact: true });
    const sources = ["orders", "archive", "inventory"].map((id, i) => ({
      ID: id,
      Name: id,
      DB: id,
      Host: "mysql.example.com",
      Port: 3306,
      UUID: "instance",
      User: "reader",
      AllowOverwrite: i !== 2,
    }));
    sources.push({ ...sources[0], ID: "other", User: "admin" });
    const file = {
      ID: "a",
      Source: "orders",
      DB: "orders",
      Name: "订单中心",
      UUID: "instance",
      Tables: 3,
      At: "2026-01-02T03:00:00Z",
      Kind: "手动",
      Bytes: 24576,
    };
    let jobs: Record<string, unknown>[] = [];
    const posts: Record<string, string>[] = [];
    await page.route("**/api", async (r) => {
      if (r.request().method() === "POST") {
        const q = r.request().postDataJSON();
        if (q.Action === "previewJob")
          return r.fulfill({ json: ["2026-12-30T05:15:00Z"] });
        posts.push(q);
        if (q.Action === "saveJob")
          jobs = [
            { ...q.Job, ID: "job1", Revision: 1, Next: "2026-12-30T05:15:00Z" },
          ];
        if (q.Action === "unprotect") sources[2].AllowOverwrite = true;
        return r.fulfill({ body: "ok" });
      }
      return r.fulfill({
        json: {
          Sources: sources,
          Files: [
            file,
            {
              ...file,
              ID: "b",
              Name: "库存",
              DB: "inventory",
              Source: "inventory",
            },
          ],
          Ready: true,
          Busy: false,
          Zone: "UTC",
          Clock: "03:00",
          Jobs: jobs,
          Locations: [{ ID: "", Name: "应用数据目录" }],
        },
      });
    });
    await page.goto("http://127.0.0.1:18737");
    await page.getByPlaceholder("管理员密码").fill("sample");
    await button("进入工作空间").click();
    await button("数据库").click();
    const item = page.locator(".connection").filter({ hasText: "archive" });
    await item.getByRole("button", { name: "备份", exact: true }).click();
    await expect(
      page.locator('dialog[open] input[value="archive"]'),
    ).toBeChecked();
    await button("开始备份").click();
    await expect(page.getByText("备份已完成并通过校验")).toBeVisible();
    expect(posts.at(-1)).toEqual({ Action: "backup", ID: "archive" });
    await button("备份与同步").click();
    await button("新建计划").click();
    await expect(button("下一步")).toBeDisabled();

    await expect(
      page.locator('form .schema-picker input[type="checkbox"]'),
    ).toHaveCount(4);
    await page.locator('form .schema-picker input[value="archive"]').check();
    await button("下一步").click();
    await expect(button("从不")).toHaveAttribute("aria-pressed", "true");
    await button("返回").click();
    await expect(
      page.locator('form .schema-picker input[value="archive"]'),
    ).toBeChecked();
    await button("下一步").click();
    await page.getByPlaceholder("例如：订单每日备份").fill("归档每日");
    await button("每天").click();
    await page.locator("[type=time]").fill("05:15");
    await button("保存计划").click();
    await expect(page.getByText("计划已保存")).toBeVisible();
    expect(posts.at(-1)).toMatchObject({
      Action: "saveJob",
      ID: "",
      Job: { Source: "archive", Clock: "05:15", Enabled: true },
    });
    await page.reload();
    await button("备份与同步").click();
    const search = page.getByLabel("搜索计划或数据库");
    await search.fill("missing");
    await expect(page.getByText("没有匹配的计划")).toBeVisible();
    await search.fill("archive");
    await button("编辑 归档每日").click();
    await expect(page.locator("[type=time]")).toHaveValue("05:15");
    await expect(page.locator(".rules-step")).toContainText("archive");
    await button("取消").click();
    await button("更多").click();
    await button("暂停").click();
    await expect(page.locator(".cycle-cell")).toContainText("已暂停");
    expect(posts.at(-1)).toMatchObject({
      Action: "saveJob",
      ID: "job1",
      Job: { Enabled: false },
    });
    await button("编辑 归档每日").click();
    await button("从不").click();
    await expect(page.locator("[type=time]")).toHaveCount(0);
    await expect(page.getByText(/失败重试/)).toHaveCount(0);
    await button("保存计划").click();
    await expect(page.locator(".cycle-cell")).toContainText("仅手动");
    expect(posts.at(-1)).toMatchObject({
      Action: "saveJob",
      Job: { Cycle: "never", Enabled: true },
    });
    expect(posts.at(-1)).not.toHaveProperty("StartNow");
    await button("立即备份").click();
    await expect.poll(() => posts.at(-1)?.Action).toBe("runJob");
    await button("执行记录").click();
    await expect(page.getByText("暂无执行记录")).toBeVisible();
    await button("备份记录").click();
    await page.getByLabel("按数据库筛选").selectOption("orders");
    await expect(page.locator("tbody tr")).toHaveCount(1);
    await button("恢复").click();
    const selects = page.locator(".restore select");
    const target = selects.nth(1);
    await expect(selects.first()).toHaveValue("a");
    await expect(target).toHaveValue("");
    for (const id of ["orders", "other", "inventory"])
      await expect(target.locator('option[value="' + id + '"]')).toBeDisabled();
    await target.selectOption("archive");
    await page.getByPlaceholder("请输入目标库名").fill("archive");
    await expect(button("确认恢复")).toBeEnabled();
    await selects.first().selectOption("b");
    await expect(target).toHaveValue("");
    await expect(page.getByPlaceholder("请输入目标库名")).toHaveValue("");
    await expect(button("确认恢复")).toBeDisabled();
    await button("数据库").click();
    await button("写入保护").click();
    const change = button("解除保护");
    await page.getByPlaceholder("请输入库名").fill("archive");
    await expect(change).toBeDisabled();
    await page.getByPlaceholder("请输入库名").fill("inventory");
    await change.click();
    await expect(page.getByText(/已解除写入保护/)).toBeVisible();
    expect(posts.at(-1)).toEqual({
      Action: "unprotect",
      ID: "inventory",
      Confirm: "inventory",
    });
    await button("返回恢复备份").click();
    await expect(selects.first()).toHaveValue("b");
    await expect(target).toHaveValue("");
    await button("恢复备份").click();
    await expect(selects.first()).toHaveValue("");
    await selects.first().selectOption("a");
    await target.selectOption("inventory");
    await page.getByPlaceholder("请输入目标库名").fill("inventory");
    await button("确认恢复").click();
    await expect(page.getByText(/恢复完成/)).toBeVisible();
    expect(posts.at(-1)).toEqual({
      Action: "restore",
      ID: "a",
      Target: "inventory",
      Confirm: "inventory",
    });
    expect(posts.filter((p) => p.Action === "restore")).toHaveLength(1);
  });
  test("清理必须逐次确认，回收站支持还原与独立删除确认", async ({ page }) => {
    const button = (name: string) =>
      page.getByRole("button", { name, exact: true });
    let trash = false,
      removed = false;
    const actions: string[] = [];
    await page.route("**/api", async (r) => {
      if (r.request().method() === "POST") {
        const q = r.request().postDataJSON();
        actions.push(q.Action);
        if (q.Action === "trash") {
          expect(q.Batch).toBe("sample-review");
          expect(q.IDs).toEqual(["f1"]);
          expect(q.Confirm).toBe("移入回收站");
          trash = true;
        }
        if (q.Action === "recover") trash = false;
        if (q.Action === "purge") {
          expect(q.Confirm).toBe("永久删除 f1");
          removed = true;
        }
        return r.fulfill({ body: "ok" });
      }
      return r.fulfill({
        json: {
          Ready: true,
          Busy: false,
          Sources: [],
          Jobs: [],
          Locations: [{ Name: "存档盘", ID: "test" }],
          Files: removed
            ? []
            : [
                {
                  ID: "f1",
                  Source: "x",
                  Kind: "自动",
                  Store: "test",
                  Bytes: 524288,
                  Name: "订单",
                  At: "2026-01-01T03:00:00Z",
                  DB: "orders",
                  Trash: trash,
                },
              ],
          Cleanup: {
            Eligible: removed || trash ? [] : ["f1"],
            Batch: trash ? "bin" : "sample-review",
            Protected: {},
          },
        },
      });
    });
    await page.goto("http://127.0.0.1:18737");
    await page.getByPlaceholder("管理员密码").fill("fake");
    await button("进入工作空间").click();
    await button("备份与同步").click();
    await button("备份记录").click();
    await button("清理建议 · 1").click();
    await expect(page.getByRole("checkbox")).not.toBeChecked();
    await page.getByRole("checkbox").check();
    await button("移入回收站（1）").click();
    await button("取消").click();
    expect(actions).toHaveLength(0);
    await button("移入回收站（1）").click();
    await button("确认移入回收站").click();
    await expect(page.getByText("暂无可清理的备份")).toBeVisible();
    await button("查看回收站").click();
    await button("还原文件").click();
    await expect(page.getByText("回收站为空")).toBeVisible();
    await button("清理建议").click();
    await page.getByRole("checkbox").check();
    await button("移入回收站（1）").click();
    await button("确认移入回收站").click();
    await expect(page.getByText("暂无可清理的备份")).toBeVisible();
    await button("查看回收站").click();
    await button("永久删除").click();
    await button("取消").click();
    expect(actions).toEqual(["trash", "recover", "trash"]);
    await button("永久删除").click();
    await button("确认永久删除").click();
    await expect(page.getByText("回收站为空")).toBeVisible();
    expect(actions).toEqual(["trash", "recover", "trash", "purge"]);
  });
});
