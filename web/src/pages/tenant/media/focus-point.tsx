import { useId } from "react";
import { useTranslation } from "react-i18next";
import { type Asset } from "@/gen/cmsy/v1/media_pb";
import { resized } from "./asset-kinds";

export interface Point {
  x: number;
  y: number;
}

const clamp = (value: number) => Math.round(Math.min(1, Math.max(0, value)) * 100) / 100;

interface Props {
  asset: Asset;
  /** The alternative text of the picture. */
  alt: string;
  point: Point;
  disabled: boolean;
  onChange: (point: Point) => void;
}

/**
 * The picture with its focus point. A click on the picture sets the point. The
 * sliders do the same for the keyboard.
 */
export function FocusPointInput({ asset, alt, point, disabled, onChange }: Props) {
  const { t } = useTranslation();
  const help = useId();
  const source = asset.resizable ? resized(asset.url, 1280) : asset.url;
  const position = `${point.x * 100}% ${point.y * 100}%`;

  const slider = (axis: keyof Point) => {
    const percent = Math.round(point[axis] * 100);
    return (
      <label className="block space-y-1 text-sm">
        <span className="font-medium">{t(`media.focus.${axis}`)}</span>
        <input
          type="range"
          min={0}
          max={100}
          step={1}
          disabled={disabled}
          className="block w-full accent-primary"
          value={percent}
          aria-valuetext={t(`media.focus.${axis}Value`, { percent })}
          onChange={(event) => onChange({ ...point, [axis]: Number(event.target.value) / 100 })}
        />
      </label>
    );
  };

  const cut = (label: string, className: string) => (
    <figure className="space-y-1">
      <div className={className}>
        <img
          src={source}
          alt=""
          className="size-full object-cover"
          style={{ objectPosition: position }}
        />
      </div>
      <figcaption className="text-xs text-muted-foreground">{label}</figcaption>
    </figure>
  );

  return (
    <fieldset className="min-w-0 space-y-3" aria-describedby={help}>
      <legend className="mb-2 text-sm font-medium">{t("media.focus.title")}</legend>
      <p id={help} className="text-sm text-muted-foreground">
        {t("media.focus.help")}
      </p>
      <div className="flex justify-center rounded-lg bg-muted p-2">
        {/* oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions -- The keyboard uses the sliders. */}
        <div
          data-testid="focus-picture"
          className={disabled ? "relative" : "relative cursor-crosshair"}
          onClick={(event) => {
            if (disabled) {
              return;
            }
            const box = event.currentTarget.getBoundingClientRect();
            onChange({
              x: clamp((event.clientX - box.left) / box.width),
              y: clamp((event.clientY - box.top) / box.height),
            });
          }}
        >
          <img src={source} alt={alt} className="block max-h-[60vh] max-w-full" />
          <span
            aria-hidden="true"
            className="pointer-events-none absolute size-6 -translate-1/2 rounded-full border-2 border-white shadow-[0_0_0_2px_black,inset_0_0_0_2px_black]"
            style={{ left: `${point.x * 100}%`, top: `${point.y * 100}%` }}
          />
        </div>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        {slider("x")}
        {slider("y")}
      </div>
      <div className="flex flex-wrap items-end gap-4">
        {cut(t("media.focus.square"), "size-32 overflow-hidden rounded-lg border")}
        {cut(t("media.focus.wide"), "aspect-video w-56 overflow-hidden rounded-lg border")}
      </div>
    </fieldset>
  );
}
