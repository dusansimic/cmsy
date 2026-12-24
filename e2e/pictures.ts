// The sample pictures of the tests. The tests make them, so that the repository
// has no picture files.
import sharp from "sharp";

const plain = (width: number, height: number, background: string) =>
  sharp({ create: { width, height, channels: 3, background } });

const quarter = (background: string, left: number, top: number) => ({
  input: { create: { width: 1500, height: 1000, channels: 3 as const, background } },
  left,
  top,
});

/**
 * A picture of 3000 x 2000 with four colors. The camera turned it: with the
 * orientation 6 it is 2000 x 3000. It has the place where it was made.
 */
function photo() {
  return plain(3000, 2000, "#d02020")
    .composite([
      quarter("#20a040", 1500, 0),
      quarter("#2040c0", 0, 1000),
      quarter("#f0f0f0", 1500, 1000),
    ])
    .withExif({
      IFD0: { ImageDescription: "secret-place-marker" },
      IFD3: { GPSLatitudeRef: "N", GPSLatitude: "44/1 49/1 0/1" },
    })
    .withMetadata({ orientation: 6 })
    .jpeg({ quality: 60 })
    .toBuffer();
}

/** Four frames of 64 x 48, each with its own color. */
function animation() {
  const [width, height, channels] = [64, 48, 3] as const;
  const frames = ["d02020", "20a040", "2040c0", "f0f0f0"].map((color) =>
    Buffer.alloc(width * height * channels, color, "hex"),
  );
  return sharp(Buffer.concat(frames), {
    raw: { width, height: height * frames.length, channels, pageHeight: height },
  })
    .gif({ delay: frames.map(() => 250), loop: 0 })
    .toBuffer();
}

const color = plain(400, 300, "#2878c8");

export const pictures = new Map([
  ["photo.jpg", await photo()],
  ["picture.webp", await color.clone().webp().toBuffer()],
  ["picture.avif", await color.clone().avif().toBuffer()],
  ["animation.gif", await animation()],
]);
