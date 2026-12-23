// Files that try to run a script or to break the server.
import type { Page } from "@playwright/test";
import { createUser, expect, signIn, test, visit } from "../fixtures.ts";
import { fileInput, hugePng, listAssets, png, sample, send, upload, uploadRow } from "../media.ts";

/** A script that shows that it ran, and that tries to send the cookies. */
const script =
  'document.documentElement.setAttribute("data-ran", "yes");' +
  'fetch("/healthz?stolen=" + encodeURIComponent(document.cookie));';

const hostileSvg = Buffer.from(
  '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40" ' +
    `onload='${script}'><script>${script.replaceAll("&", "&amp;")}</script>` +
    '<image href="/healthz?image" width="10" height="10"/></svg>',
);

const page404 = Buffer.from(`<!DOCTYPE html><html><body><script>${script}</script></body></html>`);

const attribute = (page: Page) => page.evaluate(() => document.documentElement.dataset.ran ?? "");

test("a script in an SVG or HTML file does not run", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  // No script can read the session.
  const cookies = await page.context().cookies();
  expect(cookies.map((cookie) => cookie.httpOnly)).toEqual([true]);
  const svg = await upload(page.request, tenant, "drawing.svg", hostileSvg);
  const html = await upload(page.request, tenant, "x.jpg", page404);
  expect(html).toMatchObject({
    fileName: "x.jpg.html",
    mimeType: "text/html",
    kind: "ASSET_KIND_FILE",
  });

  const asked: string[] = [];
  // Only an answer shows that a request left the browser: it also reports the
  // requests that the content policy stops.
  page.on("response", (response) => {
    if (response.url().includes("/healthz?")) {
      asked.push(response.url());
    }
  });
  const dialogs: string[] = [];
  page.on("dialog", (dialog) => dialogs.push(dialog.message()));

  // A test of the test: without the headers of cmsy the script runs.
  await page.route("**/control.svg", (route) =>
    route.fulfill({ contentType: "image/svg+xml", body: hostileSvg }),
  );
  await visit(page, "/control.svg");
  await expect.poll(() => attribute(page)).toBe("yes");
  for (const what of ["stolen", "image"]) {
    await expect.poll(() => asked.some((url) => url.includes(what))).toBe(true);
  }
  asked.length = 0;

  await visit(page, svg.url);
  await page.waitForLoadState("networkidle");
  expect(await attribute(page)).toBe("");
  expect(asked).toEqual([]);

  // HTML is a download and never a page.
  await visit(page, "about:blank");
  const download = page.waitForEvent("download");
  await page.goto(html.url).catch(() => undefined);
  expect((await download).suggestedFilename()).toBe("x.jpg.html");
  expect(asked).toEqual([]);
  expect(dialogs).toEqual([]);
});

const jpeg = sample("photo.jpg");

/** The name of the file, its content and the message of the library. */
const refusedFiles: [string, Buffer, string][] = [
  ["huge.png", hugePng(), "This picture has too many pixels. Make it smaller."],
  ["cut.jpg", jpeg.subarray(0, jpeg.length / 2), "This picture is damaged."],
  [
    "false-svg.gif",
    Buffer.from(`GIF89a<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`),
    "This picture is damaged.",
  ],
  [
    "false-postscript.jpg",
    Buffer.from("\xff\xd8\xff%!PS-Adobe-3.0\nshowpage\n", "latin1"),
    "This picture is damaged.",
  ],
  // The controls of the text direction can show a false ending.
  ["a‮gnp.exe", png(4, 4), "The server does not accept this file name. Rename the file."],
  ["..\\..\\up.png", png(4, 4), "The server does not accept this file name. Rename the file."],
];

test("hostile files are refused or stay plain files", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  await visit(page, `/t/${tenant.slug}/media`);
  await fileInput(page).setInputFiles(
    refusedFiles.map(([name, buffer]) => ({ name, mimeType: "application/octet-stream", buffer })),
  );
  for (const [name, , message] of refusedFiles) {
    await expect(uploadRow(page, name)).toContainText(message);
  }
  expect(await listAssets(page.request, tenant)).toEqual([]);
  for (const name of ["../up.png", "a/b.png", "a\nb.png"]) {
    expect(await send(page.request, tenant, name, png(4, 4))).toMatchObject({
      status: 400,
      error: "UPLOAD_ERROR_NAME",
    });
  }

  // PostScript and a PDF with a false ending are files that only download or
  // show as what they are.
  const postScript = await upload(
    page.request,
    tenant,
    "x.jpg",
    Buffer.from("%!PS-Adobe-3.0\nshowpage\n"),
  );
  expect(postScript).toMatchObject({
    mimeType: "application/postscript",
    kind: "ASSET_KIND_FILE",
  });
  const answer = await page.request.get(postScript.url);
  expect(answer.headers()["content-disposition"]).toMatch(/^attachment;/);
  // A PDF mark wins over the ending of the name.
  const pdf = Buffer.from("%PDF-1.7\n%%EOF\n", "latin1");
  const document = await upload(page.request, tenant, "x.png", pdf);
  expect(document).toMatchObject({
    fileName: "x.pdf",
    mimeType: "application/pdf",
    kind: "ASSET_KIND_FILE",
  });
  const headers = (await page.request.get(document.url)).headers();
  expect(headers["content-security-policy"]).toContain("sandbox");
  expect(headers["x-content-type-options"]).toBe("nosniff");
  // The start of a picture wins over the mark. The file is then a picture, and
  // this one is damaged.
  const both = Buffer.concat([Buffer.from("\x89PNG\r\n\x1a\n", "latin1"), pdf]);
  expect(await send(page.request, tenant, "y.png", both)).toMatchObject({
    status: 422,
    error: "UPLOAD_ERROR_BROKEN_IMAGE",
  });
});
