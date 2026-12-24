/** The form of a new webhook and of a change. */
import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Choice } from "@/components/choice";
import { DialogButtons, ModalDialog, type ReturnFocus } from "@/components/dialogs";
import { useAppForm, useServerError, useValidators, validationLogic } from "@/components/form";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { FieldError } from "@/components/ui/field";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { type Webhook, type WebhookEvent, WebhookService } from "@/gen/cmsy/v1/webhooks_pb";
import { useNoticeStore } from "@/stores/notices";
import { SecretDialog } from "./secret-dialog";
import { eventKey, webhookEvents } from "./webhook-labels";

const collectChoices = [0, 10, 30, 60, 300, 600];
const defaultCollect = 30;
const urlPattern = /^https?:\/\/[^\s#]+$/;

function useCollectLabel() {
  const { t } = useTranslation();

  return (seconds: number) => {
    if (seconds === 0) {
      return t("webhooks.collectNone");
    }
    return seconds % 60 === 0
      ? t("webhooks.minutes", { count: seconds / 60 })
      : t("webhooks.seconds", { count: seconds });
  };
}

interface Props {
  /** Undefined for a new webhook. */
  webhook?: Webhook;
  onClose: () => void;
  returnFocus: ReturnFocus;
}

export function WebhookDialog({ webhook, onClose, returnFocus }: Props) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const validators = useValidators();
  const server = useServerError();
  const show = useNoticeStore((state) => state.show);
  const collectLabel = useCollectLabel();
  const eventsId = useId();
  // The secret of the answer is only in the state of this dialog.
  const create = useMutation(WebhookService.method.createWebhook);
  const update = useMutation(WebhookService.method.updateWebhook);
  const saved = webhook?.settings;
  const savedCollect = saved?.collectSeconds ?? defaultCollect;
  // Another client can save another number.
  const collectValues = collectChoices.includes(savedCollect)
    ? collectChoices
    : [...collectChoices, savedCollect].toSorted((a, b) => a - b);

  const form = useAppForm({
    defaultValues: {
      name: saved?.name ?? "",
      url: saved?.url ?? "",
      events: saved?.events ?? ([...webhookEvents] as WebhookEvent[]),
      collect: String(savedCollect),
      enabled: saved?.enabled ?? true,
    },
    validationLogic,
    onSubmit: async ({ value }) => {
      const settings = {
        name: value.name.trim(),
        url: value.url.trim(),
        events: value.events,
        collectSeconds: Number(value.collect),
        enabled: value.enabled,
      };
      await server.run(
        async () => {
          if (webhook) {
            await update.mutateAsync({ id: webhook.id, settings });
          } else {
            await create.mutateAsync({ settings });
          }
          await queryClient.invalidateQueries();
          if (webhook) {
            show(t("webhooks.saved", { name: settings.name }));
            onClose();
          }
        },
        { [ErrorReason.ADDRESS_NOT_ALLOWED]: "url" },
        { [ErrorReason.LIMIT_REACHED]: t("webhooks.limit") },
      );
    },
  });

  if (create.data) {
    return (
      <SecretDialog
        title={t("webhooks.createdTitle", {
          name: create.data.webhook?.settings?.name ?? "",
        })}
        description={t("webhooks.secretOnce")}
        label={t("webhooks.secretLabel")}
        secret={create.data.secret}
        onClose={onClose}
        returnFocus={returnFocus}
      />
    );
  }
  return (
    <ModalDialog
      title={
        webhook ? t("webhooks.editTitle", { name: saved?.name ?? "" }) : t("webhooks.createTitle")
      }
      onClose={onClose}
      returnFocus={returnFocus}
    >
      <form.AppForm>
        <form.Form server={server}>
          <form.FormError />
          {webhook?.gone && (
            <Alert role="note">
              <AlertTitle>{t("webhooks.goneTitle")}</AlertTitle>
              <AlertDescription>{t("webhooks.goneHelp")}</AlertDescription>
            </Alert>
          )}
          <form.AppField name="name" validators={{ onDynamic: validators.text(100) }}>
            {(field) => <field.TextField label={t("webhooks.name")} autoComplete="off" required />}
          </form.AppField>
          <form.AppField
            name="url"
            validators={{
              onDynamic: ({ value }) => {
                const url = value.trim();
                if (!url) {
                  return t("validation.required");
                }
                if (url.length > 1000) {
                  return t("validation.tooLong", { max: 1000 });
                }
                const parsed = urlPattern.test(url) ? URL.parse(url) : null;
                if (!parsed) {
                  return t("webhooks.urlInvalid");
                }
                return parsed.username || parsed.password ? t("webhooks.urlUser") : undefined;
              },
            }}
          >
            {(field) => (
              <field.TextField
                label={t("webhooks.url")}
                help={t("webhooks.urlHelp")}
                type="url"
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                required
              />
            )}
          </form.AppField>
          {/* This element stays in the page, so that screen readers announce the warning. */}
          {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <output> cannot contain blocks. */}
          <div role="status" className="empty:hidden">
            <form.Subscribe selector={(state) => /^\s*http:/i.test(state.values.url)}>
              {(plain) =>
                plain && (
                  <Alert role="note">
                    <AlertTitle>{t("webhooks.httpTitle")}</AlertTitle>
                    <AlertDescription>{t("webhooks.httpText")}</AlertDescription>
                  </Alert>
                )
              }
            </form.Subscribe>
          </div>
          <form.AppField
            name="events"
            validators={{
              onDynamic: ({ value }) =>
                value.length > 0 ? undefined : t("webhooks.eventsRequired"),
            }}
          >
            {(field) => {
              const error: unknown = field.state.meta.errors[0];
              const message = typeof error === "string" ? error : undefined;
              return (
                <fieldset
                  className="space-y-2"
                  aria-describedby={message ? `${eventsId}-error` : undefined}
                >
                  <legend className="mb-2 text-sm font-medium">{t("webhooks.events")}</legend>
                  {webhookEvents.map((event) => (
                    <Choice
                      key={event}
                      type="checkbox"
                      checked={field.state.value.includes(event)}
                      // The form moves the focus to the first invalid control.
                      aria-invalid={message ? true : undefined}
                      onChange={(change) =>
                        field.handleChange(
                          webhookEvents.filter((other) =>
                            other === event
                              ? change.target.checked
                              : field.state.value.includes(other),
                          ),
                        )
                      }
                      label={t(`webhooks.event.${eventKey(event)}.name`)}
                      help={t(`webhooks.event.${eventKey(event)}.help`)}
                    />
                  ))}
                  {message && <FieldError id={`${eventsId}-error`}>{message}</FieldError>}
                </fieldset>
              );
            }}
          </form.AppField>
          <form.AppField name="collect">
            {(field) => (
              <field.SelectField
                label={t("webhooks.collect")}
                help={t("webhooks.collectHelp")}
                options={collectValues.map((seconds) => ({
                  value: String(seconds),
                  label: collectLabel(seconds),
                }))}
              />
            )}
          </form.AppField>
          {webhook && (
            <form.AppField name="enabled">
              {(field) => (
                <field.CheckboxField
                  label={t("webhooks.enabled")}
                  help={t("webhooks.enabledHelp")}
                />
              )}
            </form.AppField>
          )}
          <DialogButtons onCancel={onClose}>
            <form.SubmitButton>
              {webhook ? t("common.save") : t("webhooks.submit")}
            </form.SubmitButton>
          </DialogButtons>
        </form.Form>
      </form.AppForm>
    </ModalDialog>
  );
}
