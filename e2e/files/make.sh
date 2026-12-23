#!/bin/sh
# Makes the test files of this folder. We made them ourselves: plain colors and
# test patterns. It needs vips, ffmpeg and python3, for example:
#   mise x conda:libvips conda:ffmpeg -- sh e2e/files/make.sh
set -eu
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# A picture of 3000 x 2000 with four colors. The camera turned it: with the
# orientation 6 it is 2000 x 3000. It has the place where it was made.
python3 -I - "$tmp/plain.ppm" <<'PY'
import sys
w, h = 3000, 2000
red, green, blue, white = b"\xd0\x20\x20", b"\x20\xa0\x40", b"\x20\x40\xc0", b"\xf0\xf0\xf0"
top = red * (w // 2) + green * (w // 2)
bottom = blue * (w // 2) + white * (w // 2)
open(sys.argv[1], "wb").write(b"P6 %d %d 255\n" % (w, h) + top * (h // 2) + bottom * (h // 2))
PY
vips copy "$tmp/plain.ppm" "$tmp/plain.jpg[Q=60,keep=none]"
python3 -I - "$tmp/plain.jpg" photo.jpg <<'PY'
import struct, sys
def entry(tag, kind, count, value):
    return struct.pack("<HHII", tag, kind, count, value)
text = b"secret-place-marker\0"
ifd0 = 8
text_at = ifd0 + 2 + 3 * 12 + 4
gps_at = text_at + len(text)
numbers_at = gps_at + 2 + 2 * 12 + 4
tiff = b"II*\0" + struct.pack("<I", ifd0) + struct.pack("<H", 3)
tiff += entry(0x010E, 2, len(text), text_at) + entry(0x0112, 3, 1, 6) + entry(0x8825, 4, 1, gps_at)
tiff += struct.pack("<I", 0) + text + struct.pack("<H", 2)
tiff += entry(1, 2, 2, ord("N")) + entry(2, 5, 3, numbers_at) + struct.pack("<I", 0)
tiff += b"".join(struct.pack("<II", n, 1) for n in (44, 49, 0))
exif = b"Exif\0\0" + tiff
plain = open(sys.argv[1], "rb").read()
open(sys.argv[2], "wb").write(b"\xff\xd8\xff\xe1" + struct.pack(">H", len(exif) + 2) + exif + plain[2:])
PY

vips black "$tmp/black.v" 400 300 --bands 3
vips linear "$tmp/black.v" "$tmp/color.v" "1 1 1" "40 120 200" --uchar
vips copy "$tmp/color.v" "picture.webp[keep=none]"
vips copy "$tmp/color.v" "picture.avif[keep=none,bitdepth=8]"

quiet="-hide_banner -loglevel error -y"
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i testsrc=size=64x48:rate=4:duration=1 -loop 0 animation.gif
# A video that a browser can seek, with a key frame each second.
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i testsrc=size=160x120:rate=10:duration=6 -c:v libvpx -b:v 100k -g 10 clip.webm
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i testsrc=size=64x48:rate=10:duration=1 -c:v libx264 -pix_fmt yuv420p clip.mp4
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i sine=frequency=440:duration=1 -c:a libmp3lame -b:a 32k sound.mp3
