#!/bin/sh
# Makes the video and sound files of this folder: a test pattern and a tone. The
# tests make their pictures themselves, see pictures.ts. It needs ffmpeg:
#   mise x conda:ffmpeg -- sh e2e/files/make.sh
set -eu
cd "$(dirname "$0")"

quiet="-hide_banner -loglevel error -y"
# A video that a browser can seek, with a key frame each second.
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i testsrc=size=160x120:rate=10:duration=6 -c:v libvpx -b:v 100k -g 10 clip.webm
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i testsrc=size=64x48:rate=10:duration=1 -c:v libx264 -pix_fmt yuv420p clip.mp4
# shellcheck disable=SC2086
ffmpeg $quiet -f lavfi -i sine=frequency=440:duration=1 -c:a libmp3lame -b:a 32k sound.mp3
