import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { format, formatDistanceToNow } from "date-fns";

export function toDate(timestamp: Timestamp | undefined): Date | undefined {
  return timestamp && timestampDate(timestamp);
}

/** Date and time in the time zone of the browser. */
export function formatDateTime(date: Date): string {
  return format(date, "PPp");
}

/** For example "3 days ago". */
export function formatAgo(date: Date): string {
  return formatDistanceToNow(date, { addSuffix: true });
}
