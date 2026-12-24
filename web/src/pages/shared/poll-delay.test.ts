import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { expect, test } from "vitest";
import { DeliverySchema, DeliveryStatus } from "@/gen/cmsy/v1/webhooks_pb";
import { pollDelay } from "./poll-delay";

const now = 1_000_000;
const delivery = (status: DeliveryStatus, inMs?: number) =>
  create(DeliverySchema, {
    status,
    nextAttemptAt: inMs === undefined ? undefined : timestampFromMs(now + inMs),
  });

test("does not load again if no delivery waits or collects", () => {
  expect(pollDelay([], now)).toBe(false);
  expect(pollDelay([delivery(DeliveryStatus.SENT), delivery(DeliveryStatus.FAILED)], now)).toBe(
    false,
  );
});

test("waits until the next attempt, at least 3 s and at most 30 s", () => {
  expect(pollDelay([delivery(DeliveryStatus.WAITING)], now)).toBe(3000);
  expect(pollDelay([delivery(DeliveryStatus.WAITING, -5000)], now)).toBe(3000);
  expect(pollDelay([delivery(DeliveryStatus.COLLECTING, 10_000)], now)).toBe(10_000);
  expect(pollDelay([delivery(DeliveryStatus.WAITING, 3_600_000)], now)).toBe(30_000);
  expect(
    pollDelay(
      [delivery(DeliveryStatus.WAITING, 3_600_000), delivery(DeliveryStatus.COLLECTING, 4000)],
      now,
    ),
  ).toBe(4000);
});
