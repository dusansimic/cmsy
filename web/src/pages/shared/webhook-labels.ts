import { useTranslation } from "react-i18next";
import { DeliveryStatus, WebhookEvent } from "@/gen/cmsy/v1/webhooks_pb";

export const webhookEvents = [
  WebhookEvent.ENTRY_PUBLISHED,
  WebhookEvent.ENTRY_UNPUBLISHED,
  WebhookEvent.ENTRY_DELETED,
  WebhookEvent.ASSET_CHANGED,
  WebhookEvent.SCHEMA_CHANGED,
] as const;

// A newer server can send a value that this app does not know.
const eventKeys: Partial<
  Record<
    number,
    "entryPublished" | "entryUnpublished" | "entryDeleted" | "assetChanged" | "schemaChanged"
  >
> = {
  [WebhookEvent.ENTRY_PUBLISHED]: "entryPublished",
  [WebhookEvent.ENTRY_UNPUBLISHED]: "entryUnpublished",
  [WebhookEvent.ENTRY_DELETED]: "entryDeleted",
  [WebhookEvent.ASSET_CHANGED]: "assetChanged",
  [WebhookEvent.SCHEMA_CHANGED]: "schemaChanged",
};

export const eventKey = (event: WebhookEvent) => eventKeys[event] ?? "unknown";

const statuses: Partial<
  Record<
    number,
    {
      key: "collecting" | "waiting" | "sent" | "failed";
      variant: "outline" | "secondary" | "default" | "destructive";
    }
  >
> = {
  [DeliveryStatus.COLLECTING]: { key: "collecting", variant: "outline" },
  [DeliveryStatus.WAITING]: { key: "waiting", variant: "secondary" },
  [DeliveryStatus.SENT]: { key: "sent", variant: "default" },
  [DeliveryStatus.FAILED]: { key: "failed", variant: "destructive" },
};

export function useDeliveryStatus() {
  const { t } = useTranslation();

  return (status: DeliveryStatus) => {
    const found = statuses[status];
    return {
      label: t(`deliveries.status.${found?.key ?? "unknown"}`),
      variant: found?.variant ?? "outline",
    };
  };
}
