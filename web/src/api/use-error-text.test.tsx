import { createClient } from "@connectrpc/connect";
import { I18nextProvider } from "react-i18next";
import { expect, test } from "vitest";
import { render } from "vitest-browser-react";
import { SystemService } from "@/gen/cmsy/v1/system_pb";
import { i18n } from "@/i18n";
import { createTransport } from "./transport";
import { useErrorText } from "./use-error-text";

function Text({ error }: { error: unknown }) {
  const errorText = useErrorText();
  return <p>{errorText(error)}</p>;
}

test("says that there is no connection", async () => {
  const transport = createTransport([], () => Promise.reject(new TypeError("Failed to fetch")));
  const error = await createClient(SystemService, transport)
    .getInfo({})
    .catch((cause: unknown) => cause);

  const screen = await render(
    <I18nextProvider i18n={i18n}>
      <Text error={error} />
    </I18nextProvider>,
  );

  await expect.element(screen.getByText(/Check your network/)).toBeVisible();
});
