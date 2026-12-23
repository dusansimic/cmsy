// Each format of a file: what the library shows, the smaller copies of a
// picture, and video.
import type { Page } from "@playwright/test";
import { createUser, expect, signIn, test, visit } from "../fixtures.ts";
import { dimensions, getAsset, pdf, png, sample, tiles, upload } from "../media.ts";

const svg = Buffer.from(
  '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="30">' +
    '<rect width="40" height="30" fill="teal"/></svg>',
);

/** name, content, kind, type, width, height, resizable */
const formats: [string, Buffer, string, string, number, number, boolean][] = [
  ["photo.jpg", sample("photo.jpg"), "IMAGE", "image/jpeg", 2000, 3000, true],
  ["clear.png", png(500, 300, [200, 60, 40], 100), "IMAGE", "image/png", 500, 300, true],
  ["picture.webp", sample("picture.webp"), "IMAGE", "image/webp", 400, 300, true],
  ["picture.avif", sample("picture.avif"), "IMAGE", "image/avif", 400, 300, true],
  ["animation.gif", sample("animation.gif"), "IMAGE", "image/gif", 64, 48, false],
  ["drawing.svg", svg, "IMAGE", "image/svg+xml", 0, 0, false],
  ["paper.pdf", pdf("cmsy"), "FILE", "application/pdf", 0, 0, false],
  ["clip.mp4", sample("clip.mp4"), "VIDEO", "video/mp4", 0, 0, false],
  ["clip.webm", sample("clip.webm"), "VIDEO", "video/webm", 0, 0, false],
  ["sound.mp3", sample("sound.mp3"), "AUDIO", "audio/mpeg", 0, 0, false],
  ["notes.txt", Buffer.from("plain text"), "FILE", "text/plain", 0, 0, false],
];

test("each format has its kind, size and preview", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  for (const [name, data, kind, type, width, height, resizable] of formats) {
    const asset = await upload(page.request, tenant, name, data);
    expect(asset, name).toMatchObject({
      fileName: name,
      kind: `ASSET_KIND_${kind}`,
      mimeType: type,
      size: String(data.length),
    });
    expect([asset.width ?? 0, asset.height ?? 0, asset.resizable ?? false], name).toEqual([
      width,
      height,
      resizable,
    ]);
    const file = await page.request.get(asset.url);
    expect(file.status(), name).toBe(200);
    expect(file.headers()["content-type"], name).toContain(type);
    expect(Buffer.compare(await file.body(), data), name).toBe(0);
  }

  await visit(page, `/t/${tenant.slug}/media`);
  await expect(tiles(page)).toHaveCount(formats.length);
  for (const [name, , kind, , width, height] of formats) {
    const tile = tiles(page).filter({ has: page.getByText(name, { exact: true }) });
    await tile.scrollIntoViewIfNeeded();
    if (width > 0) {
      await expect(tile).toContainText(`${width} × ${height}`);
    }
    if (kind === "IMAGE") {
      // The picture loads and can be shown.
      await expect
        .poll(() => tile.locator("img").evaluate((img: HTMLImageElement) => img.naturalWidth), name)
        .toBeGreaterThan(0);
    } else {
      await expect(tile.locator("img")).toHaveCount(0);
      await expect(tile.locator("svg").first()).toBeVisible();
    }
  }
});

test("a picture has smaller copies in each format, without metadata", async ({
  page,
  api,
  tenant,
}) => {
  test.slow();
  await signIn(page, tenant, await createUser(api, tenant));
  const original = sample("photo.jpg");
  expect(original.includes("secret-place-marker")).toBe(true);
  const asset = await upload(page.request, tenant, "photo.jpg", original);
  // The camera turned the picture, so it is 2000 x 3000.
  for (const requested of [320, 640, 960, 1280, 1920, 2560]) {
    const width = Math.min(requested, 2000);
    for (const [format, type] of [
      ["webp", "image/webp"],
      ["avif", "image/avif"],
      ["jpeg", "image/jpeg"],
    ] as const) {
      const name = `w=${requested} ${format}`;
      const response = await page.request.get(`${asset.url}?w=${requested}&format=${format}`);
      expect(response.status(), name).toBe(200);
      expect(response.headers()["content-type"], name).toBe(type);
      const data = await response.body();
      expect(dimensions(data), name).toEqual([width, width * 1.5]);
      for (const metadata of ["secret-place-marker", "Exif\0", "ns.adobe.com/xap"]) {
        expect(data.includes(metadata), `${name}: ${metadata}`).toBe(false);
      }
    }
  }
  expect((await page.request.get(`${asset.url}?w=321`)).status()).toBe(400);
});

/** The red, green, blue and opacity of one pixel of a picture. */
const pixel = (page: Page, url: string, x: number, y: number) =>
  page.evaluate(
    async (at) => {
      const image = new Image();
      image.src = at.url;
      await image.decode();
      const canvas = document.createElement("canvas");
      canvas.width = image.naturalWidth;
      canvas.height = image.naturalHeight;
      const context = canvas.getContext("2d")!;
      context.drawImage(image, 0, 0);
      return [...context.getImageData(at.x, at.y, 1, 1).data];
    },
    { url, x, y },
  );

const near = (got: number[], want: number[]) =>
  want.forEach((value, index) => expect(Math.abs(got[index]! - value)).toBeLessThan(12));

test("keeps transparency, and the rotation of the camera", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  const clear = await upload(page.request, tenant, "clear.png", png(500, 300, [200, 60, 40], 100));
  const turned = await upload(page.request, tenant, "photo.jpg", sample("photo.jpg"));
  await visit(page, `/t/${tenant.slug}/media`);

  near(await pixel(page, `${clear.url}?w=320&format=webp`, 10, 10), [200, 60, 40, 100]);
  // JPEG has no transparency, so it is on white.
  near(await pixel(page, `${clear.url}?w=320&format=jpeg`, 10, 10), [233, 178, 171, 255]);
  // The stored picture has blue at the bottom left. Turned by 90 degrees it is
  // at the top left.
  near(await pixel(page, `${turned.url}?w=320&format=jpeg`, 10, 10), [32, 64, 192, 255]);
});

test("gives a part of a file, and a video plays and seeks", async ({ page, api, tenant }) => {
  await signIn(page, tenant, await createUser(api, tenant));
  const data = sample("clip.webm");
  const video = await upload(page.request, tenant, "clip.webm", data);
  const part = await page.request.get(video.url, { headers: { Range: "bytes=100-199" } });
  expect(part.status()).toBe(206);
  expect(part.headers()["content-range"]).toBe(`bytes 100-199/${data.length}`);
  expect(Buffer.compare(await part.body(), data.subarray(100, 200))).toBe(0);
  expect((await getAsset(page.request, tenant, video.id)).url).toBe(video.url);

  const statuses: number[] = [];
  page.on("response", (response) => {
    if (response.url().endsWith(video.url)) {
      statuses.push(response.status());
    }
  });
  await visit(page, `/t/${tenant.slug}/media/${video.id}`);
  const player = page.locator("video");
  await expect(player).toHaveJSProperty("duration", 6);
  await player.evaluate(async (element: HTMLVideoElement) => {
    element.muted = true;
    await element.play();
  });
  await expect
    .poll(() => player.evaluate((element: HTMLVideoElement) => element.currentTime))
    .toBeGreaterThan(0);
  await player.evaluate(
    (element: HTMLVideoElement) =>
      new Promise((resolve) => {
        element.addEventListener("seeked", resolve, { once: true });
        element.currentTime = 4;
      }),
  );
  await expect
    .poll(() => player.evaluate((element: HTMLVideoElement) => element.currentTime))
    .toBeGreaterThan(4);
  // The browser asks for parts.
  expect(statuses).toContain(206);
});
