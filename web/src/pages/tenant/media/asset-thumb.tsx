import { cn } from "cn";
import { File, FileText, Film, ImageIcon, Music } from "lucide-react";
import { useState } from "react";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import { resized } from "./asset-kinds";

function KindIcon({ asset, className }: { asset: Asset; className?: string }) {
  const Icon =
    asset.kind === AssetKind.IMAGE
      ? ImageIcon
      : asset.kind === AssetKind.VIDEO
        ? Film
        : asset.kind === AssetKind.AUDIO
          ? Music
          : asset.mimeType === "application/pdf"
            ? FileText
            : File;

  return (
    <span className={cn("flex items-center justify-center", className)}>
      <Icon aria-hidden="true" className="size-1/2 max-h-10 max-w-10 text-muted-foreground" />
    </span>
  );
}

function Picture({ asset, sizes, className }: { asset: Asset; sizes: string; className?: string }) {
  const [state, setState] = useState<"loading" | "loaded" | "failed">("loading");
  const { url, resizable, placeholder } = asset;

  if (state === "failed") {
    return <KindIcon asset={asset} className={className} />;
  }
  return (
    <img
      src={resizable ? resized(url, 320) : url}
      srcSet={resizable ? `${resized(url, 320)} 320w, ${resized(url, 640)} 640w` : undefined}
      sizes={resizable ? sizes : undefined}
      // The name of the file is always next to the picture.
      alt=""
      loading="lazy"
      decoding="async"
      className={cn("bg-cover bg-center", className)}
      // The small picture shows until the picture is there.
      style={
        state === "loading" && placeholder.startsWith("data:image/")
          ? { backgroundImage: `url("${placeholder}")` }
          : undefined
      }
      onLoad={() => setState("loaded")}
      onError={() => setState("failed")}
    />
  );
}

interface Props {
  asset: Asset;
  /** How wide the picture is on the screen, as in the attribute "sizes". */
  sizes: string;
  className?: string;
}

/** A small view of an asset: the picture, or an icon of the kind of file. */
export function AssetThumb({ asset, sizes, className }: Props) {
  return asset.kind === AssetKind.IMAGE ? (
    <Picture key={asset.url} asset={asset} sizes={sizes} className={className} />
  ) : (
    <KindIcon asset={asset} className={className} />
  );
}
