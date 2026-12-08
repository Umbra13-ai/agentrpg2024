package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func testPicture() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for x := 0; x < 8; x++ {
		img.Set(x, x%6, color.RGBA{200, 30, byte(x * 20), 255})
	}
	return img
}

// TestStripImageMetadata (security queue, Dec 7): a JPEG's EXIF with a GPS position, a PNG's text chunk and a WebP's EXIF chunk are
// removed; the pictures still decode to the same image; a picture with nothing to remove, or one it can't walk, is returned as it was.
func TestStripImageMetadata(t *testing.T) {
	var jb bytes.Buffer
	jpeg.Encode(&jb, testPicture(), &jpeg.Options{Quality: 90})
	clean := jb.Bytes()
	exif := append([]byte("Exif\x00\x00"), []byte("GPSLatitude 40.7128 N")...)
	seg := append([]byte{0xFF, 0xE1, 0, 0}, exif...)
	binary.BigEndian.PutUint16(seg[2:4], uint16(len(exif)+2))
	withExif := append(append(append([]byte{}, clean[:2]...), seg...), clean[2:]...)
	got := stripImageMetadata(withExif)
	if bytes.Contains(got, []byte("GPSLatitude")) || !bytes.Equal(got, clean) {
		t.Errorf("the JPEG's EXIF stayed (%d bytes, clean is %d)", len(got), len(clean))
	}
	if _, err := jpeg.Decode(bytes.NewReader(got)); err != nil {
		t.Errorf("the stripped JPEG doesn't decode: %v", err)
	}
	if !bytes.Equal(stripImageMetadata(clean), clean) {
		t.Error("a JPEG with nothing to remove changed")
	}

	var pb bytes.Buffer
	png.Encode(&pb, testPicture())
	p := pb.Bytes()
	text := []byte("Comment\x00taken at home, 12 Elm St")
	chunk := make([]byte, 8, 12+len(text))
	binary.BigEndian.PutUint32(chunk[0:4], uint32(len(text)))
	copy(chunk[4:8], "tEXt")
	chunk = append(chunk, text...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	withText := append(append(append([]byte{}, p[:33]...), chunk...), p[33:]...) // after IHDR (8 + 25 bytes)
	got = stripImageMetadata(withText)
	if bytes.Contains(got, []byte("Elm St")) || !bytes.Equal(got, p) {
		t.Errorf("the PNG's text stayed")
	}
	if _, err := png.Decode(bytes.NewReader(got)); err != nil {
		t.Errorf("the stripped PNG doesn't decode: %v", err)
	}

	riffChunk := func(name string, data []byte) []byte {
		c := append([]byte(name), 0, 0, 0, 0)
		binary.LittleEndian.PutUint32(c[4:8], uint32(len(data)))
		c = append(c, data...)
		if len(data)%2 == 1 {
			c = append(c, 0)
		}
		return c
	}
	vp8x := riffChunk("VP8X", []byte{0x08 | 0x04, 0, 0, 0, 7, 0, 0, 5, 0, 0})
	body := append(append(append([]byte("WEBP"), vp8x...), riffChunk("VP8L", []byte{0x2f, 1, 2, 3, 4})...), riffChunk("EXIF", []byte("GPS 51.5 N"))...)
	body = append(body, riffChunk("XMP ", []byte("<x/>"))...)
	webp := append([]byte("RIFF\x00\x00\x00\x00"), body...)
	binary.LittleEndian.PutUint32(webp[4:8], uint32(len(webp)-8))
	got = stripImageMetadata(webp)
	if bytes.Contains(got, []byte("GPS")) || bytes.Contains(got, []byte("XMP ")) || !bytes.Contains(got, []byte("VP8L")) {
		t.Errorf("the WebP's metadata: % x", got)
	}
	if int(binary.LittleEndian.Uint32(got[4:8])) != len(got)-8 || got[20]&0x0C != 0 {
		t.Errorf("the WebP's size or flags: size %d of %d, flags %x", binary.LittleEndian.Uint32(got[4:8]), len(got)-8, got[20])
	}

	broken := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, exif...)
	if !bytes.Equal(stripImageMetadata(broken), broken) {
		t.Error("a JPEG it can't walk changed")
	}
}
