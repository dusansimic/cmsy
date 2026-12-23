import { Code } from "@connectrpc/connect";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { useErrorText } from "@/api/use-error-text";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  type GetProviderTestResponse,
  ProviderProblem,
  ProviderService,
  ProviderTestState,
} from "@/gen/cmsy/v1/providers_pb";
import { browser, isWebAddress } from "@/lib/browser";

const pollMs = 2000;

const problemKeys = {
  [ProviderProblem.DISCOVERY_FAILED]: "discovery",
  [ProviderProblem.ISSUER_MISMATCH]: "issuer",
  [ProviderProblem.SIGNING_ALGORITHM]: "algorithm",
  [ProviderProblem.LOGIN_FAILED]: "login",
  [ProviderProblem.EMAIL_MISSING]: "emailMissing",
  [ProviderProblem.EMAIL_NOT_VERIFIED]: "emailNotVerified",
  [ProviderProblem.DOMAIN_NOT_ALLOWED]: "domain",
} as const;

const problemKey = (problem: ProviderProblem) =>
  (problemKeys as Partial<Record<number, (typeof problemKeys)[keyof typeof problemKeys]>>)[
    problem
  ] ?? "unknown";

function Outcome({ result }: { result: GetProviderTestResponse }) {
  const { t } = useTranslation();
  const claims = Object.entries(result.claims).toSorted(([a], [b]) => a.localeCompare(b));

  return (
    <div className="space-y-4">
      {result.problems.length > 0 && (
        <ul className="space-y-2">
          {result.problems.map((problem) => (
            <li key={problem}>
              <Alert variant="destructive">
                <AlertTitle>{t(`provider.problems.${problemKey(problem)}.title`)}</AlertTitle>
                <AlertDescription>
                  {t(`provider.problems.${problemKey(problem)}.solution`)}
                </AlertDescription>
              </Alert>
            </li>
          ))}
        </ul>
      )}
      {claims.length > 0 && (
        <div className="space-y-2">
          <h3 className="font-medium">{t("provider.claims")}</h3>
          <dl className="divide-y rounded-lg border text-sm">
            {claims.map(([name, value]) => (
              <div key={name} className="p-2 sm:flex sm:gap-3">
                <dt className="shrink-0 font-mono text-muted-foreground sm:w-40">{name}</dt>
                <dd className="min-w-0 font-mono wrap-anywhere">{value}</dd>
              </div>
            ))}
          </dl>
        </div>
      )}
    </div>
  );
}

function TestResult({ testId }: { testId: string }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const result = useQuery(
    ProviderService.method.getProviderTest,
    { testId },
    {
      // The admin looks at the other window while this one waits.
      refetchIntervalInBackground: true,
      refetchInterval: (query) => {
        const state = query.state.data?.state;
        const done = state === ProviderTestState.PASSED || state === ProviderTestState.FAILED;
        return done || query.state.error?.code === Code.NotFound ? false : pollMs;
      },
    },
  );

  const status = () => {
    if (result.error?.code === Code.NotFound) {
      return t("provider.testGone");
    }
    if (result.error && !result.data) {
      return errorText(result.error);
    }
    if (result.data?.state === ProviderTestState.PASSED) {
      return t("provider.testPassed");
    }
    if (result.data?.state === ProviderTestState.FAILED) {
      return t("provider.testFailed");
    }
    return t("provider.testWaiting");
  };

  return (
    <div className="space-y-4">
      {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <output> is for a calculation. */}
      <p role="status" className="font-medium">
        {status()}
      </p>
      {result.data && <Outcome result={result.data} />}
    </div>
  );
}

/** Starts a real login in a new window, and shows its result. */
export function ProviderTest({ changed }: { changed: boolean }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const start = useMutation(ProviderService.method.startProviderTest);
  const [test, setTest] = useState<{ id: string; blockedUrl: string }>();
  const id = useId();

  const run = async () => {
    // Open the window now. After the call, the browser would block it.
    const opened = browser.openWindow();
    setTest(undefined);
    try {
      const { url, testId } = await start.mutateAsync({});
      // Without an address, the test failed already.
      const usable = url !== "" && isWebAddress(url);
      if (usable) {
        opened?.location.replace(url);
      } else {
        opened?.close();
      }
      setTest({ id: testId, blockedUrl: usable && !opened ? url : "" });
    } catch {
      // The mutation keeps the error.
      opened?.close();
    }
  };

  return (
    <section aria-labelledby={id} className="space-y-4 border-t pt-6">
      <h2 id={id} className="text-lg font-medium">
        {t("provider.testSection")}
      </h2>
      <p className="text-sm text-muted-foreground">
        {changed ? t("provider.testSavedOnly") : t("provider.testLead")}
      </p>
      <Button
        variant="outline"
        disabled={changed || start.isPending}
        focusableWhenDisabled
        onClick={() => void run()}
      >
        {t("provider.test")}
      </Button>
      {start.isError && (
        <Alert variant="destructive">
          <AlertDescription>{errorText(start.error)}</AlertDescription>
        </Alert>
      )}
      {test?.blockedUrl && (
        <p>
          <a
            href={test.blockedUrl}
            target="_blank"
            rel="noopener noreferrer"
            className={buttonVariants({ variant: "link" })}
          >
            {t("provider.openTest")}
          </a>
        </p>
      )}
      {test && <TestResult key={test.id} testId={test.id} />}
    </section>
  );
}
