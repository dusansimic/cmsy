import { cn } from "cn";
import type { ReactNode } from "react";

export interface Column {
  header: string;
  /** The header is only for screen readers, such as for a column of buttons. */
  hideHeader?: boolean;
  className?: string;
}

interface Props<Row> {
  label: string;
  columns: Column[];
  rows: Row[];
  rowKey: (row: Row) => string;
  /** One cell for each column, in the same order. */
  renderCells: (row: Row) => ReactNode[];
  rowClassName?: (row: Row) => string | undefined;
}

// A change of the CSS "display" can remove the table meaning in a browser, so
// the roles are explicit.
/* oxlint-disable jsx-a11y/no-redundant-roles, jsx-a11y/no-interactive-element-to-noninteractive-role */

/** A table that shows each row as a card on a narrow screen. */
export function DataTable<Row>({
  label,
  columns,
  rows,
  rowKey,
  renderCells,
  rowClassName,
}: Props<Row>) {
  const renderRow = (row: Row) => {
    const cells = renderCells(row);
    return columns.map((column, index) => (
      <td
        role="cell"
        key={column.header}
        className={cn(
          "px-2 py-2 align-middle wrap-anywhere max-sm:flex max-sm:items-center max-sm:justify-between max-sm:gap-4 max-sm:py-1",
          column.className,
          // A card does not show the name of a value that is not there.
          !cells[index] && "max-sm:hidden",
        )}
      >
        {!column.hideHeader && (
          <span aria-hidden="true" className="shrink-0 text-muted-foreground sm:hidden">
            {column.header}
          </span>
        )}
        <div className="min-w-0 max-sm:ml-auto max-sm:text-right">{cells[index]}</div>
      </td>
    ));
  };

  return (
    <table role="table" aria-label={label} className="w-full text-left text-sm max-sm:block">
      <thead role="rowgroup" className="max-sm:sr-only">
        <tr role="row" className="border-b">
          {columns.map((column) => (
            <th
              role="columnheader"
              scope="col"
              key={column.header}
              className="px-2 py-2 font-medium"
            >
              <span className={cn(column.hideHeader && "sr-only")}>{column.header}</span>
            </th>
          ))}
        </tr>
      </thead>
      <tbody role="rowgroup" className="max-sm:block max-sm:space-y-3">
        {rows.map((row) => (
          <tr
            role="row"
            key={rowKey(row)}
            className={cn(
              "border-b last:border-b-0 max-sm:block max-sm:rounded-lg max-sm:border max-sm:p-2 max-sm:last:border-b",
              rowClassName?.(row),
            )}
          >
            {renderRow(row)}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
