// Package pdftest writes small PDFs for tests, hostile ones included.
package pdftest

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"math/rand/v2"
	"strings"
)

// Build writes a PDF with a 720 x 720 point page per content stream,
// Helvetica as /F1 and, with img, a w x h RGB image as /Im0.
func Build(pages []string, img []byte, w, h int) []byte {
	return build(pages, "", img, w, h)
}

// Bomb is a small PDF whose one page unpacks to mb MB of line drawing.
func Bomb(mb int) []byte {
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestSpeed)
	line := bytes.Repeat([]byte("0 0 m 700 700 l S\n"), 1<<16)
	for range mb << 20 / len(line) {
		zw.Write(line)
	}
	zw.Close()
	return build([]string{z.String()}, " /Filter /FlateDecode", nil, 0, 0)
}

func build(pages []string, filter string, img []byte, w, h int) []byte {
	var b bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	b.WriteString("%PDF-1.4\n")
	kids := make([]string, len(pages))
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 5+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	if img != nil {
		obj(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", w, h, len(img), img))
	} else {
		obj("<< >>")
	}
	for i, c := range pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 720 720] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> /XObject << /Im0 4 0 R >> >> >>", 6+2*i))
		obj(fmt.Sprintf("<< /Length %d%s >>\nstream\n%s\nendstream", len(c), filter, c))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

// Noise is w x h RGB pixels of noise, the same each time.
func Noise(w, h int) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	b := make([]byte, w*h*3)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// NoisePage draws a w x h noise image over a whole page, under the word Noise.
func NoisePage(w, h int) []byte {
	return Build([]string{"q 720 0 0 720 0 0 cm /Im0 Do Q\nBT /F1 24 Tf 40 680 Td (Noise) Tj ET\n"}, Noise(w, h), w, h)
}
