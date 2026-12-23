import { expect, test } from "@playwright/test";

test("is ready when Postgres and S3 answer", async ({ request }) => {
  const response = await request.get("/readyz");

  expect(response.status()).toBe(200);
  expect(await response.json()).toEqual({ status: "ok", checks: { postgres: "ok", s3: "ok" } });
});

test("does not give the web app for an unknown API path", async ({ request }) => {
  const response = await request.get("/api/there-is-no-such-thing", {
    headers: { accept: "text/html" },
  });

  expect(response.status()).toBe(404);
  expect(response.headers()["content-type"]).not.toContain("text/html");
});

test("fails on purpose", async ({ request }) => {
  const response = await request.get("/readyz");

  expect(response.status()).toBe(418);
});
