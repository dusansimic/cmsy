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

const sizeUnits = ["byte", "kilobyte", "megabyte", "gigabyte"] as const;

/** For example "1.2 MB". */
export function formatSize(bytes: number): string {
  let size = bytes;
  let unit = 0;
  while (size >= 1000 && unit < sizeUnits.length - 1) {
    size /= 1000;
    unit++;
  }
  return new Intl.NumberFormat(undefined, {
    style: "unit",
    unit: sizeUnits[unit],
    maximumFractionDigits: unit === 0 ? 0 : 1,
  }).format(size);
}
