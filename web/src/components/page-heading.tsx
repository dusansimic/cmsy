import type { ReactNode } from "react";

export function PageHeading({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="space-y-2">
      <h1 className="text-3xl font-semibold tracking-tight text-balance">{title}</h1>
      <p className="text-base text-muted-foreground text-pretty">{children}</p>
    </div>
  );
}
