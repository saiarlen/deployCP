// Run with generated test fixtures, playwright-core and a local Chrome.
// The test browser receives no real panel data or external network access.
const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");
const path = require("node:path");
const fixtures = process.env.DEPLOYCP_RENDER_FIXTURES;
assert(fixtures && path.isAbsolute(fixtures), "Set DEPLOYCP_RENDER_FIXTURES");
const assets = path.resolve(process.env.DEPLOYCP_TEST_ASSETS || path.join(__dirname, "../frontend/assets"));
const cases = [
  ["services", "services", "Managed System Services"],
  ["security", "security", "Database tools"],
  ["firewall", "firewall", "Sync SSH ports"],
  ["enroll", "", "Two-factor authentication required"],
  ["profile", "", "Active sessions"],
  ["site", "ssl", "Domain aliases"],
  ["operations", "operations", "Backups"],
];

async function check(browser, width) {
  const page = await browser.newPage({viewport: {width, height: 860}, offline: true});
  const failures = [];
  page.on("pageerror", error => failures.push(error.message));
  let current;
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== "http://deploycp.invalid") {
      failures.push("Unexpected remote origin " + url.origin);
      return route.abort();
    }
    if (url.pathname.startsWith("/settings/runtime-versions/")) {
      return route.fulfill({status: 400, json: {ok:false, error:"Fixture request refused"}});
    }
    if (req.resourceType() === "document") {
      return route.fulfill({path: path.join(fixtures, current + ".html")});
    }
    if (url.pathname.startsWith("/assets/")) {
      const file = path.resolve(assets, "." + url.pathname.slice(7));
      if (file.startsWith(assets + path.sep)) {
        try {
          return await route.fulfill({path: file});
        } catch {
          failures.push("Missing asset " + url.pathname);
          return route.abort();
        }
      }
    }
    return route.fulfill({json: []});
  });
  for (const [view, tab, label] of cases) {
    current = view;
    await page.goto("http://deploycp.invalid/" + view + "?tab=" + tab);
    if (tab) {
      const active = page.locator(".manage-tab-active, .settings-tab-active").first();
      assert.equal(await active.getAttribute("data-tab"), tab);
    }
    const heading = page.getByText(label, {exact: true}).first();
    await heading.waitFor({state: "visible", timeout: 5000});
    await heading.evaluate(el => el.scrollIntoView({block:"center"}));
    if (view === "enroll") {
      assert.equal(await page.locator("script, a").count(), 0);
      assert.equal(await page.getByText("Sign out", {exact:true}).evaluate(el => el.form.getAttribute("action")), "/logout");
      assert.equal(await page.getByText("Set up authenticator", {exact:true}).evaluate(el => el.form.getAttribute("action")), "/profile/factor/start");
    } else {
      assert(await page.evaluate(() => !!window.jQuery && !!document.querySelector("svg")));
    }
    assert.equal(await page.evaluate(() => document.body.scrollWidth), width);
    await page.screenshot({path: path.join(fixtures, view + width + ".png"), animations: "disabled"});
    if (view === "services") {
      const cards = page.locator("[data-runtime-card]");
      assert.equal(await cards.count(), 4);
      assert.equal(await cards.locator('select.runtime-version-select').count(), 4);
      assert.equal(await cards.locator('input[name="version"]:not([type="hidden"])').count(), 0);
      assert.equal(await page.locator('[data-runtime-card="python"] [data-runtime-action="set-default"]').count(), 0);
      for (const form of await cards.locator(".runtime-controls").all()) {
        const select = form.locator("select");
        const options = select.locator('option:not([value=""])');
        const count = await options.count();
        assert.equal(await select.isDisabled(), count === 0);
        assert(await form.locator("button").isDisabled());
        if (count) {
          const value = await options.first().getAttribute("value");
          await select.selectOption(value);
          assert(await form.locator("button").isEnabled());
          assert.equal(await form.evaluate(el => new FormData(el).get("version")), value);
          if (width >= 1024) {
            assert.equal((await select.boundingBox()).y, (await form.locator("button").boundingBox()).y);
          }
        }
      }
      const section = page.locator("#runtime-management").locator("..");
      const target = width < 640 ? page.locator('[data-runtime-card="php"]') : section;
      await target.evaluate(el => el.scrollIntoView({block:"center"}));
      await target.screenshot({
        path: path.join(fixtures, "runtimes" + width + ".png"), animations: "disabled"
      });
      // Exercise form serialization, async interception and retry after an error.
      for (const form of await cards.locator('[data-runtime-action="install"]:has(select:enabled)').all()) {
        const button = form.locator("button");
        const action = await form.getAttribute("action");
        const [req] = await Promise.all([
          page.waitForRequest(r => new URL(r.url()).pathname === action, {timeout: 5000}),
          button.click()
        ]);
        assert.equal(req.method(), "POST");
        assert.equal(req.headers().prefer, "respond-async");
        assert.equal(req.headers()["x-deploycp-async"], "runtime");
        assert(req.postData().includes('name="_csrf"'));
        assert(req.postData().includes('name="version"\r\n\r\n' + await form.locator("select").inputValue()));
        await page.locator("#runtime-terminal-output").filter({hasText:"Fixture request refused"}).waitFor({timeout:5000});
        await page.locator("#runtime-terminal-close").click();
        assert(await button.isEnabled());
      }
    }
    if (view === "security") {
      assert.equal(await page.locator("[data-runtime-card]").count(), 0);
      current = "services";
      await Promise.all([
        page.waitForEvent("domcontentloaded", {timeout: 5000}),
        page.locator('.settings-tab[data-tab="services"]').click()
      ]);
      assert.equal(new URL(page.url()).searchParams.get("tab"), "services");
      await page.locator('[data-runtime-card="node"]').waitFor({state:"visible", timeout:5000});
    }
    if (view === "operations") {
      const edited = await page.evaluate(async () => {
        await new Promise((resolve, reject) =>
          window.require(["vs/editor/editor.main"], resolve, reject));
        const root = document.createElement("div");
        root.style.cssText = "width: 300px; height: 180px";
        document.body.appendChild(root);
        const editor = monaco.editor.create(root, {language: "php", value: "<?php "});
        try {
          // Exercise a lazily loaded language module and the text model offline.
          await new Promise((resolve, reject) =>
            window.require(["vs/basic-languages/php/php"], resolve, reject));
          editor.setPosition({lineNumber: 1, column: 7});
          editor.trigger("keyboard", "type", {text: "echo 42;"});
          return editor.getValue();
        } finally {
          editor.dispose();
          root.remove();
        }
      });
      assert.equal(edited, "<?php echo 42;");
    }
    assert.deepEqual(failures, []);
    console.log("PASS offline", view, width);
  }
  await page.close();
}

(async () => {
  const browser = await chromium.launch({channel: "chrome", headless: true});
  try {
    for (const width of [390, 1280]) await check(browser, width);
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
