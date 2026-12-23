import { Loader2 } from "lucide-react";

/** Shows that a button works. The button text says what it does. */
export function BusyIcon() {
  return <Loader2 aria-hidden="true" className="animate-spin" />;
}
