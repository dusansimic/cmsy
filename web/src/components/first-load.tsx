import { PageFrame } from "@/components/page-frame";
import { Loading } from "@/components/query-state";

/** The first load of a lazy page shows this. */
export function FirstLoad() {
  return (
    <PageFrame>
      <Loading />
    </PageFrame>
  );
}
