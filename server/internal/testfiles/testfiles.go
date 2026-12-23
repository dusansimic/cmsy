// Package testfiles makes the files of the tests of pictures: good, damaged
// and hostile ones. No file is from another person.
package testfiles

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"slices"
	"testing"
)

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Noise is a picture that does not compress to almost nothing.
func Noise(width, height int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // test data
	for y := range height {
		for x := range width {
			v := uint8(random.IntN(64)) //nolint:gosec // below 64
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x%192) + v, G: uint8(y%192) + v, B: v, A: 255})
		}
	}
	return img
}

// JPEG is a picture of the size.
func JPEG(t testing.TB, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	check(t, jpeg.Encode(&buf, Noise(width, height), nil))
	return buf.Bytes()
}

// PNG writes the picture as PNG.
func PNG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	check(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// SecretPlace is a text in the metadata of photo.
const SecretPlace = "secret-place-marker"

// Photo is a JPEG as a camera makes it: turned by 90 degrees with the
// orientation 6, and with the place where it was made.
func Photo(t testing.TB, width, height int) []byte {
	t.Helper()
	le := binary.LittleEndian
	entry := func(b []byte, tag, kind uint16, count, value uint32) []byte {
		b = le.AppendUint16(le.AppendUint16(b, tag), kind)
		return le.AppendUint32(le.AppendUint32(b, count), value)
	}
	const (
		ifd0      = 8
		ifd0Size  = 2 + 3*12 + 4
		textAt    = ifd0 + ifd0Size
		textSize  = len(SecretPlace) + 1
		gpsAt     = textAt + textSize
		gpsSize   = 2 + 2*12 + 4
		rationals = gpsAt + gpsSize
	)
	tiff := []byte{'I', 'I', 42, 0, ifd0, 0, 0, 0}
	tiff = le.AppendUint16(tiff, 3)
	tiff = entry(tiff, 0x010e, 2, uint32(textSize), textAt) // ImageDescription
	tiff = entry(tiff, 0x0112, 3, 1, 6)                     // Orientation
	tiff = entry(tiff, 0x8825, 4, 1, uint32(gpsAt))         // GPS
	tiff = le.AppendUint32(tiff, 0)
	tiff = append(tiff, SecretPlace+"\x00"...)
	tiff = le.AppendUint16(tiff, 2)
	tiff = entry(tiff, 1, 2, 2, uint32('N'))       // GPSLatitudeRef
	tiff = entry(tiff, 2, 5, 3, uint32(rationals)) // GPSLatitude
	tiff = le.AppendUint32(tiff, 0)
	for _, n := range []uint32{44, 49, 0} {
		tiff = le.AppendUint32(le.AppendUint32(tiff, n), 1)
	}
	exif := append([]byte("Exif\x00\x00"), tiff...)
	plain := JPEG(t, width, height)
	out := []byte{0xff, 0xd8, 0xff, 0xe1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(exif)+2)) //nolint:gosec // test data
	out = append(out, exif...)
	return append(out, plain[2:]...)
}

func chunk(out []byte, kind string, data []byte) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(data))) //nolint:gosec // test data
	body := append([]byte(kind), data...)
	out = append(out, body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
}

// Bomb is a small PNG with one bit for each pixel, all 0. rows are the rows of
// data that the file really has.
func Bomb(t testing.TB, width, height, rows int) []byte {
	t.Helper()
	header := binary.BigEndian.AppendUint32(nil, uint32(width))    //nolint:gosec // test data
	header = binary.BigEndian.AppendUint32(header, uint32(height)) //nolint:gosec // test data
	header = append(header, 1, 0, 0, 0, 0)
	var data bytes.Buffer
	z := zlib.NewWriter(&data)
	row := make([]byte, 1+(width+7)/8)
	for range rows {
		_, err := z.Write(row)
		check(t, err)
	}
	check(t, z.Close())
	out := []byte("\x89PNG\r\n\x1a\n")
	out = chunk(out, "IHDR", header)
	out = chunk(out, "IDAT", data.Bytes())
	return chunk(out, "IEND", nil)
}

// WithSize changes the size in the header of a JPEG.
func WithSize(t testing.TB, file []byte, width, height uint16) []byte {
	t.Helper()
	i := bytes.Index(file, []byte{0xff, 0xc0})
	if i < 0 {
		t.Fatal("the file has no frame header")
	}
	out := slices.Clone(file)
	binary.BigEndian.PutUint16(out[i+5:], height)
	binary.BigEndian.PutUint16(out[i+7:], width)
	return out
}

// GIF is an animation of small pictures.
func GIF(t testing.TB, frames int) []byte {
	t.Helper()
	out := gif.GIF{}
	for i := range frames {
		frame := image.NewPaletted(image.Rect(0, 0, 8, 8), palette.Plan9)
		frame.SetColorIndex(i%8, i/8%8, uint8(i%250+1))
		out.Image = append(out.Image, frame)
		out.Delay = append(out.Delay, 1)
	}
	var buf bytes.Buffer
	check(t, gif.EncodeAll(&buf, &out))
	return buf.Bytes()
}
