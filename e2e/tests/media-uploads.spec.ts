// The list of uploads: many files, cancel, errors, and leaving the page.
import type { Page, Route } from "@playwright/test";
import {
  asTenant,
  createUser,
  expect,
  rpc,
  signIn,
  type Tenant,
  test,
  visit,
} from "../fixtures.ts";
import { fileInput, listAssets, png, sparse, tiles, uploadRow } from "../media.ts";

const file = (name: string) => ({ name, mimeType: "image/png", buffer: png(8, 8) });

const uploads = "**/upload/**";

/** Holds each upload until the test lets it go. */
async function hold(page: Page) {
  const held: Route[] = [];
  let released = false;
  await page.route(uploads, async (route) => {
    if (released) {
      await route.continue();
    } else {
      held.push(route);
    }
  });
  return {
    held,
    release: async () => {
      released = true;
      await Promise.all(held.splice(0).map((route) => route.continue()));
    },
  };
}

async function library(page: Page, tenant: Tenant) {
  await visit(page, `/t/${tenant.slug}/media`);
  await expect(page.getByRole("button", { name: "Upload files" })).toBeVisible();
}

test.beforeEach(async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant, "ROLE_EDITOR"));
});

test("sends many files, three at the same time", async ({ page, tenant }) => {
  let running = 0;
  let most = 0;
  // The route only holds each upload for a moment: route.fetch() of WebKit
  // would send it without the file.
  await page.route(uploads, async (route) => {
    most = Math.max(most, ++running);
    await new Promise((resolve) => setTimeout(resolve, 300));
    await route.continue();
  });
  page.on("response", (response) => {
    if (response.url().includes("/upload/")) {
      running--;
    }
  });
  await library(page, tenant);
  const names = Array.from({ length: 8 }, (_, i) => `file-${i + 1}.png`);
  await fileInput(page).setInputFiles(names.map(file));

  for (const name of names) {
    await expect(uploadRow(page, name)).toContainText("Uploaded.");
  }
  await expect(tiles(page)).toHaveCount(8);
  expect(most).toBe(3);
});

test("cancel sends nothing, and a lost connection can be tried again", async ({ page, tenant }) => {
  const { held } = await hold(page);
  await library(page, tenant);
  await fileInput(page).setInputFiles(file("stopped.png"));
  await expect.poll(() => held.length).toBe(1);
  await page.getByRole("button", { name: "Cancel the upload of stopped.png" }).click();
  await expect(uploadRow(page, "stopped.png")).toHaveCount(0);
  await page.unroute(uploads);

  await page.route(uploads, (route) => route.abort("connectionreset"));
  await fileInput(page).setInputFiles(file("lost.png"));
  await expect(uploadRow(page, "lost.png")).toContainText("No answer from the server.");
  await page.unroute(uploads);
  await page.getByRole("button", { name: "Try again: lost.png" }).click();
  await expect(uploadRow(page, "lost.png")).toContainText("Uploaded.");
  const assets = await listAssets(page.request, tenant);
  expect(assets.map((asset) => asset.fileName)).toEqual(["lost.png"]);
});

for (const answer of ["refused by the server", "lost"]) {
  test(`goes to the login page if the session ended and the upload is ${answer}`, async ({
    page,
    tenant,
  }) => {
    const { held } = await hold(page);
    await library(page, tenant);
    await fileInput(page).setInputFiles(file("late.png"));
    await expect.poll(() => held.length).toBe(1);
    await rpc(page.request, "AuthService/Logout", {}, asTenant(tenant));

    // Some browsers lose the answer of a refused upload.
    await (answer === "lost" ? held[0]!.abort("connectionreset") : held[0]!.continue());

    await expect(page).toHaveURL(new RegExp(`/t/${tenant.slug}/login`));
  });
}

test("refuses a file that is too large before it sends it", async ({ page, tenant }, testInfo) => {
  const sent: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/upload/")) {
      sent.push(request.url());
    }
  });
  await library(page, tenant);
  await fileInput(page).setInputFiles(sparse(testInfo.outputPath("large.bin"), 200_000_000));

  await expect(uploadRow(page, "large.bin")).toContainText(
    "The file is too large. The limit is 100 MB.",
  );
  expect(sent).toEqual([]);
});

// Some browsers lose the answer if the server closes the connection before they
// sent the whole file.
test("the browser gets the answer of a large upload that is refused", async ({
  page,
  tenant,
}, testInfo) => {
  await library(page, tenant);
  await page.evaluate(() => {
    const input = document.createElement("input");
    input.type = "file";
    input.id = "large";
    document.body.append(input);
  });
  await page.locator("#large").setInputFiles(sparse(testInfo.outputPath("large.bin"), 90_000_000));
  for (const [address, sentName, status] of [
    // A name with a text direction control.
    [`/upload/${tenant.slug}`, "a%E2%80%AE.bin", 400],
    [`/upload/${tenant.slug}/01920000-0000-7000-8000-000000000000`, "a.bin", 404],
  ] as const) {
    const got = await page.evaluate(
      ({ path, name }) =>
        new Promise<number>((resolve) => {
          const request = new XMLHttpRequest();
          request.open("POST", path);
          request.setRequestHeader("Cmsy-File-Name", name);
          request.addEventListener("loadend", () => resolve(request.status));
          request.send(document.querySelector<HTMLInputElement>("#large")!.files![0]);
        }),
      { path: address, name: sentName },
    );
    expect(got, address).toBe(status);
  }
});

test("uploads go on inside the app, and the browser asks before it leaves", async ({
  page,
  tenant,
}) => {
  const { held, release } = await hold(page);
  await library(page, tenant);
  // A browser asks only after the user did something on the page.
  await page.getByRole("heading", { level: 1 }).click();
  await fileInput(page).setInputFiles(file("slow.png"));
  await expect.poll(() => held.length).toBe(1);

  const asked: string[] = [];
  page.on("dialog", async (dialog) => {
    asked.push(dialog.type());
    await dialog.dismiss();
  });
  await page.close({ runBeforeUnload: true });
  await expect.poll(() => asked).toEqual(["beforeunload"]);

  await page.getByRole("button", { name: "Sign out" }).click();
  const signOut = page.getByRole("alertdialog", { name: "Sign out while files upload?" });
  await signOut.getByRole("button", { name: "Cancel" }).click();

  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Content", exact: true })
    .click();
  await expect(page.getByRole("button", { name: "Upload files" })).toBeHidden();
  await release();
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Media" }).click();
  await expect(uploadRow(page, "slow.png")).toContainText("Uploaded.");
  await expect(tiles(page)).toHaveCount(1);
});

test("takes files that are dropped from the desktop", async ({ page, tenant }) => {
  await library(page, tenant);
  const transfer = await page.evaluateHandle(
    (bytes) => {
      const data = new DataTransfer();
      for (const name of ["first.png", "second.png"]) {
        data.items.add(new File([new Uint8Array(bytes)], name, { type: "image/png" }));
      }
      return data;
    },
    [...png(8, 8)],
  );
  await page.dispatchEvent("main", "dragover", { dataTransfer: transfer });
  await page.dispatchEvent("main", "drop", { dataTransfer: transfer });

  await expect(uploadRow(page, "first.png")).toContainText("Uploaded.");
  await expect(uploadRow(page, "second.png")).toContainText("Uploaded.");
  await expect(tiles(page)).toHaveCount(2);
});
