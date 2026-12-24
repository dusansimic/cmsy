import { type Delivery, DeliveryStatus } from "@/gen/cmsy/v1/webhooks_pb";
import { toDate } from "@/lib/format";

const minMs = 3000;
/** A collecting delivery gets more events, so look again also before its time. */
const maxMs = 30_000;

export const isPending = ({ status }: Delivery) =>
  status === DeliveryStatus.COLLECTING || status === DeliveryStatus.WAITING;

/**
 * The time until the list loads again. False if no delivery waits. A retry can
 * be hours away, so the list then loads less often.
 */
export function pollDelay(deliveries: Delivery[], now = Date.now()): number | false {
  const due = deliveries
    .filter(isPending)
    .map((delivery) => (toDate(delivery.nextAttemptAt)?.getTime() ?? now) - now);
  return due.length > 0 ? Math.min(maxMs, Math.max(minMs, Math.min(...due))) : false;
}
