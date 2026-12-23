import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { verifyWebhook, WebhookVerificationError } from "./index.js";

// The test vector of the Standard Webhooks reference libraries:
// https://github.com/standard-webhooks/standard-webhooks/blob/main/libraries/go/webhook_test.go
const secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw";
const id = "msg_p5jXN8AQM9LWM0D4loKWxJek";
const timestamp = 1614265330;
const body = '{"test": 2432232314}';
const signature = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=";

function headers(changes: Record<string, string> = {}): Headers {
  return new Headers({
    "webhook-id": id,
    "webhook-timestamp": String(timestamp),
    "webhook-signature": signature,
    ...changes,
  });
}

describe("verifyWebhook", () => {
  beforeEach(() => {
    vi.useFakeTimers({ now: timestamp * 1000 });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  test("accepts the test vector", async () => {
    await expect(verifyWebhook({ body, headers: headers(), secret })).resolves.toBeUndefined();
  });

  test("accepts the body as bytes and the secret without its prefix", async () => {
    const input = {
      body: new TextEncoder().encode(body),
      headers: headers(),
      secret: secret.replace("whsec_", ""),
    };
    await expect(verifyWebhook(input)).resolves.toBeUndefined();
  });

  test("reads header names without regard to case", async () => {
    const input = new Headers({
      "Webhook-Id": id,
      "Webhook-Timestamp": String(timestamp),
      "Webhook-Signature": signature,
    });
    await expect(verifyWebhook({ body, headers: input, secret })).resolves.toBeUndefined();
  });

  test("accepts one valid signature between other ones", async () => {
    const list = `v1a,${"A".repeat(86)}== v1,not-base64! v1,Ceo5qEr07ixe2NLpvHk3FH9bwy/WavXrAFQ/9tdO6mc= ${signature}`;
    await expect(
      verifyWebhook({ body, headers: headers({ "webhook-signature": list }), secret }),
    ).resolves.toBeUndefined();
  });

  test.each([
    ["a changed body", { body: '{"test":2432232314}' }],
    ["another secret", { secret: "whsec_C2FVsBQIhrscChlQIMV+b5sSYspob7oD" }],
    ["a changed id", { headers: headers({ "webhook-id": "msg_other" }) }],
    ["a changed timestamp", { headers: headers({ "webhook-timestamp": String(timestamp + 1) }) }],
    ["a cut signature", { headers: headers({ "webhook-signature": signature.slice(0, -5) }) }],
    [
      "a signature without version",
      { headers: headers({ "webhook-signature": signature.slice(3) }) },
    ],
    [
      "a signature of another version",
      { headers: headers({ "webhook-signature": signature.replace("v1,", "v2,") }) },
    ],
  ])("rejects %s", async (_name, change) => {
    await expect(verifyWebhook({ body, headers: headers(), secret, ...change })).rejects.toThrow(
      new WebhookVerificationError("no signature matches"),
    );
  });

  test.each(["webhook-id", "webhook-timestamp", "webhook-signature"])(
    "rejects a request without %s",
    async (name) => {
      const input = headers();
      input.delete(name);
      await expect(verifyWebhook({ body, headers: input, secret })).rejects.toThrow(
        new WebhookVerificationError(`missing header ${name}`),
      );
    },
  );

  test.each(["soon", "1614265330.5", "-1"])("rejects the timestamp %s", async (value) => {
    await expect(
      verifyWebhook({ body, headers: headers({ "webhook-timestamp": value }), secret }),
    ).rejects.toThrow(WebhookVerificationError);
  });

  test.each([-300, 300])("accepts a clock difference of %i seconds", async (seconds) => {
    vi.setSystemTime((timestamp + seconds) * 1000);
    await expect(verifyWebhook({ body, headers: headers(), secret })).resolves.toBeUndefined();
  });

  test.each([-301, 301])("rejects a clock difference of %i seconds", async (seconds) => {
    vi.setSystemTime((timestamp + seconds) * 1000);
    await expect(verifyWebhook({ body, headers: headers(), secret })).rejects.toThrow(
      "too old or in the future",
    );
  });

  test("fails for a secret that is not base64", async () => {
    const result = verifyWebhook({ body, headers: headers(), secret: "whsec_not_base64" });
    // A wrong configuration is not the fault of the request.
    await expect(result).rejects.not.toBeInstanceOf(WebhookVerificationError);
  });
});

test("fails on purpose", () => {
  expect(true).toBe(false);
});
