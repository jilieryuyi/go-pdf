package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"testing"
)

func imageXObjectPDFForTest(dictionary string, payload []byte) []byte {
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 10 10] /Resources << /XObject << /Im1 4 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R >>\nendobj\n"),
	}
	stream := bytes.NewBuffer(nil)
	fmt.Fprintf(stream, "4 0 obj\n%s /Length %d >>\nstream\n", dictionary, len(payload))
	stream.Write(payload)
	stream.WriteString("\nendstream\nendobj\n")
	objects = append(objects, stream.Bytes())

	var data bytes.Buffer
	data.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = data.Len()
		data.Write(object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n", len(offsets))
	data.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(offsets); i++ {
		fmt.Fprintf(&data, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefOffset)
	return data.Bytes()
}

func TestDecodePageImageXObjectRGB(t *testing.T) {
	payload := []byte{0x12, 0x80, 0xf0}
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8", payload)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if decoded.Width != 1 || decoded.Height != 1 || !bytes.Equal(decoded.Pixels, []byte{0x12, 0x80, 0xf0, 0xff}) {
		t.Fatalf("decoded image = %#v, pixels %v", decoded, decoded.Pixels)
	}
	decoded.Pixels[0] = 0
	again, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if again.Pixels[0] != 0x12 { t.Fatal("decoded pixels alias mutable caller storage") }
}

func TestDecodePageImageXObjectFlateFilter(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{0x20, 0x40, 0x60}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode", encoded.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(decoded.Pixels, []byte{0x20, 0x40, 0x60, 0xff}) {
		t.Fatalf("Flate image pixels = %v", decoded.Pixels)
	}
}

func TestDecodePageImageXObjectRejectsLimitsAndWrongSubtype(t *testing.T) {
	payload := []byte{1, 2, 3}
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8", payload)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{MaxEncodedBytes: 2}); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("encoded budget error = %v, want ErrResourceLimit", err)
	}
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{MaxPixelBytes: 3}); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("pixel budget error = %v, want ErrResourceLimit", err)
	}
	if err := doc.Close(); err != nil { t.Fatal(err) }

	masked := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", payload)
	maskedDoc, err := OpenPDF(bytes.NewReader(masked), int64(len(masked)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := maskedDoc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrUnsupported) {
		t.Fatalf("soft-mask error = %v, want ErrUnsupported", err)
	}
	_ = maskedDoc.Close()

	dct := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", payload)
	dctDoc, err := OpenPDF(bytes.NewReader(dct), int64(len(dct)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	if _, err := dctDoc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrUnsupported) {
		t.Fatalf("DCT filter error = %v, want ErrUnsupported", err)
	}
	_ = dctDoc.Close()

	form := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1]", nil)
	formDoc, err := OpenPDF(bytes.NewReader(form), int64(len(form)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer formDoc.Close()
	if _, err := formDoc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrUnsupported) {
		t.Fatalf("form XObject error = %v, want ErrUnsupported", err)
	}
}
