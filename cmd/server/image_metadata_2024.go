package main

// Picture metadata (security queue, Dec 7): an uploaded portrait is stored and served as sent, so a phone photo's EXIF (the camera, the time,
// often the GPS position where it was taken) went out to everyone who watched the table. stripImageMetadata removes the metadata blocks
// of a JPEG, PNG or WebP without decoding the pixels, so the picture is byte for byte the same image: JPEG's APP1 (EXIF, XMP), APP12,
// APP13 (Photoshop/IPTC) and comment segments; PNG's text, time and eXIf chunks; WebP's EXIF and XMP chunks (and their VP8X flags). The
// colour profile (JPEG APP2, PNG iCCP, WebP ICCP) stays, so colours don't change. Anything it can't walk is returned unchanged. It runs on
// every upload after checkPortraitImage and again when a picture is served, which covers the pictures stored before it existed.

import (
	"bytes"
	"encoding/binary"
)

func stripImageMetadata(b []byte) []byte {
	switch {
	case len(b) > 4 && b[0] == 0xFF && b[1] == 0xD8:
		return stripJPEGMetadata(b)
	case len(b) > 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return stripPNGMetadata(b)
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return stripWebPMetadata(b)
	}
	return b
}

// stripJPEGMetadata walks the segments up to the image data (SOS) and leaves out the metadata ones.
func stripJPEGMetadata(b []byte) []byte {
	out := make([]byte, 0, len(b))
	out = append(out, 0xFF, 0xD8)
	i, dropped := 2, false
	for i+4 <= len(b) {
		if b[i] != 0xFF {
			return b // not a segment where one should be: leave the file as it is
		}
		marker := b[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0xDA { // start of scan: the rest is the image
			out = append(out, b[i:]...)
			if !dropped {
				return b
			}
			return out
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) { // markers without a length
			out = append(out, b[i:i+2]...)
			i += 2
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+2 : i+4]))
		if n < 2 || i+2+n > len(b) {
			return b
		}
		switch marker {
		case 0xE1, 0xEC, 0xED, 0xFE: // APP1 (EXIF, XMP), APP12, APP13 (IPTC), COM
			dropped = true
		default:
			out = append(out, b[i:i+2+n]...)
		}
		i += 2 + n
	}
	return b
}

// stripPNGMetadata keeps every chunk but the text, time and EXIF ones.
func stripPNGMetadata(b []byte) []byte {
	out := append(make([]byte, 0, len(b)), b[:8]...)
	i, dropped := 8, false
	for i+12 <= len(b) {
		n := int(binary.BigEndian.Uint32(b[i : i+4]))
		end := i + 12 + n
		if n < 0 || end > len(b) {
			return b
		}
		switch string(b[i+4 : i+8]) {
		case "tEXt", "zTXt", "iTXt", "tIME", "eXIf":
			dropped = true
		default:
			out = append(out, b[i:end]...)
		}
		i = end
	}
	if !dropped || i != len(b) {
		return b
	}
	return out
}

// stripWebPMetadata leaves out the EXIF and XMP chunks, clears their VP8X flags and fixes the RIFF size.
func stripWebPMetadata(b []byte) []byte {
	out := append(make([]byte, 0, len(b)), b[:12]...)
	i, dropped, vp8x := 12, false, -1
	for i+8 <= len(b) {
		n := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		end := i + 8 + n + n%2
		if n < 0 || end > len(b) {
			return b
		}
		switch string(b[i : i+4]) {
		case "EXIF", "XMP ":
			dropped = true
		default:
			if string(b[i:i+4]) == "VP8X" {
				vp8x = len(out)
			}
			out = append(out, b[i:end]...)
		}
		i = end
	}
	if !dropped || i != len(b) {
		return b
	}
	if vp8x >= 0 && vp8x+8 < len(out) {
		out[vp8x+8] &^= 0x08 | 0x04 // the EXIF and XMP flags
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}
