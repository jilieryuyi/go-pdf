package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/internal/font"
	"github.com/jilieryuyi/go-pdf/internal/content"
	pdfimage "github.com/jilieryuyi/go-pdf/internal/image"
	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func imageXObjectPDFForTest(dictionary string, payload []byte, extraObjects ...[]byte) []byte {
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
	objects = append(objects, extraObjects...)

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


func imageInvocationPDFForTest(content string) []byte {
	image := []byte{1, 2, 3}
	contentBytes := []byte(content)
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 10 10] /Resources << /XObject << /Im1 4 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
	}
	imageStream := bytes.NewBuffer(nil)
	fmt.Fprintf(imageStream, "4 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length %d >>\nstream\n", len(image))
	imageStream.Write(image)
	imageStream.WriteString("\nendstream\nendobj\n")
	contentStream := bytes.NewBuffer(nil)
	fmt.Fprintf(contentStream, "5 0 obj\n<< /Length %d >>\nstream\n", len(contentBytes))
	contentStream.Write(contentBytes)
	contentStream.WriteString("\nendstream\nendobj\n")
	objects = append(objects, imageStream.Bytes(), contentStream.Bytes())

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

func TestTracePageImageXObjectInvocationsTracksCTMAndOrder(t *testing.T) {
	data := imageInvocationPDFForTest("/Im1 Do q 2 0 0 3 4 5 cm /Im1 Do Q /Im1 Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	invocations, err := doc.TracePageImageXObjectInvocations(0, ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	if len(invocations) != 3 { t.Fatalf("got %d invocations, want 3", len(invocations)) }
	if invocations[0].ResourceName != "Im1" || invocations[1].ResourceName != "Im1" || invocations[2].ResourceName != "Im1" {
		t.Fatalf("resource names = %#v", invocations)
	}
	if !(invocations[0].Offset < invocations[1].Offset && invocations[1].Offset < invocations[2].Offset) {
		t.Fatalf("invocation offsets are not ordered: %#v", invocations)
	}
	want := []geometry.Matrix{
		geometry.Identity(),
		{A: 2, D: 3, E: 4, F: 5},
		geometry.Identity(),
	}
	for i := range want {
		if invocations[i].CTM != want[i] {
			t.Errorf("invocation %d CTM = %+v, want %+v", i, invocations[i].CTM, want[i])
		}
	}
}

func TestTracePageImageXObjectInvocationsRejectsMalformedStateAndDo(t *testing.T) {
	for _, content := range []string{
		"q",
		"Q",
		"1 Do",
		"/Im1 /Im2 Do",
		"1 0 0 1 0 cm",
	} {
		t.Run(content, func(t *testing.T) {
			data := imageInvocationPDFForTest(content)
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil { t.Fatal(err) }
			defer doc.Close()
			if _, err := doc.TracePageImageXObjectInvocations(0, ContentParseOptions{}); err == nil {
				t.Fatalf("malformed content %q was accepted", content)
			}
		})
	}
}

func TestImageDecodeContextErrorPrefersCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	parseErr := fmt.Errorf("synthetic image decode failure")
	if got := imageDecodeContextError(ctx, parseErr); got != context.Canceled {
		t.Fatalf("error = %v, want context.Canceled to take precedence", got)
	}

	ctx = context.Background()
	if got := imageDecodeContextError(ctx, parseErr); got != parseErr {
		t.Fatalf("error = %v, want original decode error", got)
	}
}

func TestDecodePageImageXObjectRejectsNilDocument(t *testing.T) {
	var doc *Document

	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("DecodePageImageXObject error = %v, want ErrInvalidInput", err)
	}
	if _, err := doc.DecodePageImageXObjectContext(context.Background(), 0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("DecodePageImageXObjectContext error = %v, want ErrInvalidInput", err)
	}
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

func TestDecodeImageSamplesWithBudgetLeaseContextReleasesOnCancellation(t *testing.T) {
	budget := NewBudget(Limits{MaxDecodedBytes: 1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	samples, release, err := decodeImageSamplesWithBudgetLeaseContext(ctx, []byte{0x80}, nil, 1, func(size int64) (func(), error) {
		if size != 1 { t.Fatalf("reservation size = %d, want 1", size) }
		lease, reserveErr := budget.ReserveLease("decoded_bytes", size)
		if reserveErr == nil { cancel() }
		return lease, reserveErr
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("decode error = %v, want context.Canceled", err)
	}
	if samples != nil || release != nil {
		t.Fatalf("canceled decode returned samples or a live lease: samples=%v release=%v", samples, release != nil)
	}
	if used := budget.Used("decoded_bytes"); used != 0 {
		t.Fatalf("decoded_bytes after cancellation = %d, want 0", used)
	}
}

func TestDecodePageImageXObjectExplicitMaskStreamAppliesBinaryCoverage(t *testing.T) {
	for _, tc := range []struct {
		name string
		maskByte byte
		decode string
		wantAlpha byte
	}{
		{name: "default decode one is transparent", maskByte: 0x80, wantAlpha: 0},
		{name: "default decode zero is opaque", maskByte: 0x00, wantAlpha: 255},
		{name: "inverted decode makes one opaque", maskByte: 0x80, decode: " /Decode [1 0]", wantAlpha: 255},
		{name: "inverted decode makes zero transparent", maskByte: 0x00, decode: " /Decode [1 0]", wantAlpha: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maskStream := bytes.NewBuffer(nil)
			fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1%s /Length 1 >>\nstream\n", tc.decode)
			maskStream.WriteByte(tc.maskByte)
			maskStream.WriteString("\nendstream\nendobj\n")
			data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil { t.Fatal(err) }
			defer doc.Close()
			decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
			if err != nil { t.Fatal(err) }
			if got := decoded.Pixels[3]; got != tc.wantAlpha { t.Fatalf("alpha = %d, want %d", got, tc.wantAlpha) }
		})
	}
}

func TestDecodePageImageXObjectExplicitMaskStreamFlateDecode(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{0x80}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	maskPayload := compressed.Bytes()
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1 /Filter /FlateDecode /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if got := decoded.Pixels[3]; got != 0 { t.Fatalf("Flate explicit mask alpha = %d, want 0", got) }
	if used := doc.Budget().Used("decoded_bytes"); used != 0 {
		t.Fatalf("decoded_bytes budget after successful explicit mask decode = %d, want 0", used)
	}
}

func TestDecodePageImageXObjectMaskNestedDecodedByteBudget(t *testing.T) {
	for _, maskKind := range []string{"soft", "explicit"} {
		for _, tc := range []struct {
			name string
			limit int64
			wantErr bool
		}{
			{name: "parent samples leave no room for mask", limit: 3, wantErr: true},
			{name: "exact combined parent and mask sample budget", limit: 4},
		} {
			t.Run(maskKind+"/"+tc.name, func(t *testing.T) {
				maskObject := bytes.NewBuffer(nil)
				if maskKind == "soft" {
					fmt.Fprint(maskObject, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n")
				} else {
					fmt.Fprint(maskObject, "5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1 /Length 1 >>\nstream\n")
				}
				maskObject.WriteByte(0x80)
				maskObject.WriteString("\nendstream\nendobj\n")
				key := "/SMask"
				if maskKind == "explicit" { key = "/Mask" }
				dictionary := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 %s 5 0 R", key)
				data := imageXObjectPDFForTest(dictionary, []byte{0x12, 0x80, 0xf0}, maskObject.Bytes())
				doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{Limits: Limits{MaxDecodedBytes: tc.limit}})
				if err != nil { t.Fatal(err) }
				defer doc.Close()
				_, err = doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
				if tc.wantErr {
					if !IsCode(err, ErrResourceLimit) { t.Fatalf("decode error = %v, want ErrResourceLimit", err) }
				} else if err != nil { t.Fatalf("decode: %v", err) }
				if used := doc.Budget().Used("decoded_bytes"); used != 0 {
					t.Fatalf("decoded_bytes after %s mask decode = %d, want 0", maskKind, used)
				}
			})
		}
	}
}

func TestDecodePageImageXObjectExplicitMaskStreamEncodedBudget(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{0x00}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	maskPayload := compressed.Bytes()
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1 /Filter /FlateDecode /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{MaxEncodedBytes: 3}); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("explicit mask encoded budget error = %v, want ErrResourceLimit (mask encoded bytes %d)", err, len(maskPayload))
	}
}

func TestDecodePageImageXObjectExplicitMaskStreamRejectsDimensionMismatch(t *testing.T) {
	maskStream := []byte("5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 2 /Height 1 /BitsPerComponent 1 /Length 1 >>\nstream\n\x00\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("dimension mismatch error = %v, want ErrMalformedPDF", err)
	}
}

func TestDecodePageImageXObjectExplicitMaskRejectsInvalidDecodeArray(t *testing.T) {
	for _, decode := range []string{"[0.2 0.8]", "[0 0]", "[1 1]", "[0 1 0]"} {
		t.Run(decode, func(t *testing.T) {
			maskStream := bytes.NewBuffer(nil)
			fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1 /Decode %s /Length 1 >>\nstream\n", decode)
			maskStream.WriteByte(0x80)
			maskStream.WriteString("\nendstream\nendobj\n")
			data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil { t.Fatal(err) }
			defer doc.Close()
			if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrMalformedPDF) {
				t.Fatalf("invalid /Decode %s error = %v, want ErrMalformedPDF", decode, err)
			}
			if used := doc.Budget().Used("decoded_bytes"); used != 0 {
				t.Fatalf("decoded_bytes budget after invalid /Decode = %d, want 0", used)
			}
		})
	}
}

func TestDecodePageImageXObjectExplicitMaskStreamAppliesTransparency(t *testing.T) {
	payload := []byte{0x12, 0x80, 0xf0}
	maskPayload := []byte{0x80}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1 /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", payload, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if got, want := decoded.Pixels[3], byte(0); got != want {
		t.Fatalf("explicit image-mask alpha = %d, want %d", got, want)
	}
}

func TestDecodePageImageXObjectSoftMaskOverridesExplicitMaskStream(t *testing.T) {
	parentPayload := []byte{0x12, 0x80, 0xf0}
	softMaskPayload := []byte{0x80}
	softMaskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(softMaskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n", len(softMaskPayload))
	softMaskStream.Write(softMaskPayload)
	softMaskStream.WriteString("\nendstream\nendobj\n")
	explicitMaskPayload := []byte{0x80}
	explicitMaskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(explicitMaskStream, "6 0 obj\n<< /Type /XObject /Subtype /Image /ImageMask true /Width 1 /Height 1 /BitsPerComponent 1 /Length %d >>\nstream\n", len(explicitMaskPayload))
	explicitMaskStream.Write(explicitMaskPayload)
	explicitMaskStream.WriteString("\nendstream\nendobj\n")
	dictionary := "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 6 0 R /SMask 5 0 R"
	data := imageXObjectPDFForTest(dictionary, parentPayload, softMaskStream.Bytes(), explicitMaskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if got, want := decoded.Pixels[3], byte(128); got != want {
		t.Fatalf("soft-mask alpha = %d, want %d despite unsupported explicit /Mask stream", got, want)
	}
}

func TestDecodePageImageXObjectSoftMaskIgnoresDanglingColorKeyMask(t *testing.T) {
	parentPayload := []byte{0x12, 0x80, 0xf0}
	softMaskPayload := []byte{0x80}
	softMaskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(softMaskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n", len(softMaskPayload))
	softMaskStream.Write(softMaskPayload)
	softMaskStream.WriteString("\nendstream\nendobj\n")
	dictionary := "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 99 0 R /SMask 5 0 R"
	data := imageXObjectPDFForTest(dictionary, parentPayload, softMaskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatalf("valid /SMask must ignore dangling lower-priority /Mask: %v", err) }
	if got, want := decoded.Pixels[3], byte(128); got != want {
		t.Fatalf("soft-mask alpha = %d, want %d while dangling /Mask is ignored", got, want)
	}
}

func TestDecodePageImageXObjectSoftMaskIgnoresMalformedColorKeyMask(t *testing.T) {
	parentPayload := []byte{0x12, 0x80, 0xf0}
	softMaskPayload := []byte{0x80}
	softMaskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(softMaskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n", len(softMaskPayload))
	softMaskStream.Write(softMaskPayload)
	softMaskStream.WriteString("\nendstream\nendobj\n")
	dictionary := "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 42 /SMask 5 0 R"
	data := imageXObjectPDFForTest(dictionary, parentPayload, softMaskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if got, want := decoded.Pixels[3], byte(128); got != want {
		t.Fatalf("soft-mask alpha = %d, want %d while /Mask is ignored", got, want)
	}
}

func TestDecodePageImageXObjectScalarMaskIsMalformed(t *testing.T) {
	for _, mask := range []string{"42", "/Invalid", "(not-a-mask)"} {
		t.Run(mask, func(t *testing.T) {
			data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask "+mask, []byte{1, 2, 3})
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil { t.Fatal(err) }
			defer doc.Close()
			if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrMalformedPDF) {
				t.Fatalf("scalar /Mask %s error = %v, want ErrMalformedPDF", mask, err)
			}
		})
	}
}

func TestDecodePageImageXObjectMaskReferenceToNonStreamIsMalformed(t *testing.T) {
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask 5 0 R", []byte{1, 2, 3}, []byte("5 0 obj\n42\nendobj\n"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("non-stream /Mask reference error = %v, want ErrMalformedPDF", err)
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
	if _, err := maskedDoc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrMalformedPDF) {
		t.Fatalf("dangling soft-mask reference error = %v, want ErrMalformedPDF", err)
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


func TestBuildPageImageDisplayListEnforcesAggregatePixelBudgetAfterOwnershipTransfer(t *testing.T) {
	data := imageInvocationPDFForTest("/Im1 Do /Im1 Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	if _, err := doc.BuildPageImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{MaxTotalPixelBytes: 7}); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("7-byte aggregate image budget error = %v, want ErrResourceLimit", err)
	}
	list, err := doc.BuildPageImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{MaxTotalPixelBytes: 8})
	if err != nil { t.Fatalf("8-byte aggregate image budget: %v", err) }
	if list.Len() != 2 { t.Fatalf("image command count = %d, want 2", list.Len()) }
	if got := displayListImagePixelBytes(list); got != 8 { t.Fatalf("retained image bytes = %d, want 8", got) }
}
func TestBuildPageImageDisplayListMapsImageAndContentOrder(t *testing.T) {
	data := imageInvocationPDFForTest("/Im1 Do q 2 0 0 3 4 5 cm /Im1 Do Q /Im1 Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	list, err := doc.BuildPageImageDisplayList(0, ContentParseOptions{}, ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if list.Len() != 3 { t.Fatalf("image command count = %d, want 3", list.Len()) }
	wantTransforms := []geometry.Matrix{
		{A: 1, D: -1, F: 1},
		{A: 2, D: -3, E: 4, F: 8},
		{A: 1, D: -1, F: 1},
	}
	for i, command := range list.Commands {
		if command.Kind != display.KindImage || command.Image == nil {
			t.Fatalf("command %d is not an image: %+v", i, command)
		}
		if command.Transform != wantTransforms[i] {
			t.Errorf("command %d image transform = %+v, want %+v", i, command.Transform, wantTransforms[i])
		}
		if command.Image.Width() != 1 || command.Image.Height() != 1 {
			t.Errorf("command %d image dimensions = %dx%d", i, command.Image.Width(), command.Image.Height())
		}
		if i > 0 && list.Commands[i-1].ContentOffset >= command.ContentOffset {
			t.Errorf("image commands are not in content order: %d then %d", list.Commands[i-1].ContentOffset, command.ContentOffset)
		}
	}
	if list.Commands[1].Bounds.Min != (geometry.Point{X: 4, Y: 5}) || list.Commands[1].Bounds.Max != (geometry.Point{X: 6, Y: 8}) {
		t.Fatalf("transformed image bounds = %+v", list.Commands[1].Bounds)
	}
}

func TestBuildPageCombinedDisplayListIncludesImageXObjects(t *testing.T) {
	data := imageInvocationPDFForTest("/Im1 Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 100)
	if err != nil { t.Fatal(err) }
	if list.Len() != 1 || list.Commands[0].Kind != display.KindImage {
		t.Fatalf("combined display list = %+v, want one image command", list.Commands)
	}
}


func TestBuildPageCombinedDisplayListRestoresImageClipAfterGraphicsState(t *testing.T) {
	data := imageInvocationPDFForTest("q 0 0 5 5 re W n /Im1 Do Q /Im1 Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 100)
	if err != nil { t.Fatal(err) }
	images := make([]display.Command, 0, 2)
	for _, command := range list.Commands {
		if command.Kind == display.KindImage {
			images = append(images, command)
		}
	}
	if len(images) != 2 {
		t.Fatalf("image command count = %d, want 2", len(images))
	}
	if len(images[0].ActiveClips) != 1 {
		t.Fatalf("first image active clip count = %d, want 1", len(images[0].ActiveClips))
	}
	if len(images[1].ActiveClips) != 0 {
		t.Fatalf("second image active clip count = %d, want 0 after Q", len(images[1].ActiveClips))
	}
}

func TestBuildPageCombinedDisplayListCarriesPathClipIntoImage(t *testing.T) {
	data := imageInvocationPDFForTest("0 0 5 5 re W n /Im1 Do")
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	list, err := doc.BuildPageCombinedDisplayList(0, PageTextOptions{}, font.TrueTypeGlyphExpansionOptions{}, 0.1, 100)
	if err != nil { t.Fatal(err) }
	var imageCommand *display.Command
	for i := range list.Commands {
		if list.Commands[i].Kind == display.KindImage {
			imageCommand = &list.Commands[i]
			break
		}
	}
	if imageCommand == nil { t.Fatalf("combined list has no image command: %+v", list.Commands) }
	if len(imageCommand.ActiveClips) != 1 {
		t.Fatalf("image active clip count = %d, want 1", len(imageCommand.ActiveClips))
	}
	if imageCommand.ClipTransform != geometry.Identity() {
		t.Fatalf("image clip transform = %+v, want identity", imageCommand.ClipTransform)
	}
}


// formTestDictionaryWithLength inserts /Length inside the root dictionary.
// It recognizes nested dictionaries and literal strings so nested >> tokens
// cannot be mistaken for the root dictionary terminator.
func formTestDictionaryWithLength(source string, length int) string {
	data := bytes.TrimSpace([]byte(source))
	depth, literalDepth := 0, 0
	escaped, comment, hexString := false, false, false
	rootClose := -1
	for i := 0; i < len(data); i++ {
		ch := data[i]
		if comment {
			if ch == '\n' || ch == '\r' {
				comment = false
			}
			continue
		}
		if literalDepth > 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '(' {
				literalDepth++
			} else if ch == ')' {
				literalDepth--
			}
			continue
		}
		if hexString {
			if ch == '>' {
				hexString = false
			}
			continue
		}
		if ch == '%' {
			comment = true
			continue
		}
		if ch == '(' {
			literalDepth = 1
			continue
		}
		if ch == '<' && i+1 < len(data) && data[i+1] == '<' {
			depth++
			i++
			continue
		}
		if ch == '<' {
			hexString = true
			continue
		}
		if ch == '>' && i+1 < len(data) && data[i+1] == '>' {
			depth--
			if depth == 0 {
				rootClose = i
			}
			i++
		}
	}
	if rootClose >= 0 {
		prefix := bytes.TrimRight(data[:rootClose], " \t\r\n")
		return string(prefix) + fmt.Sprintf(" /Length %d ", length) + string(data[rootClose:])
	}
	return string(data) + fmt.Sprintf(" /Length %d >>", length)
}

func TestFormTestDictionaryWithLengthHandlesNestedDictionaries(t *testing.T) {
	complete := "<< /Type /XObject /Resources << /Font << /F1 8 0 R >> >> >>"
	wantComplete := "<< /Type /XObject /Resources << /Font << /F1 8 0 R >> >> /Length 12 >>"
	if got := formTestDictionaryWithLength(complete, 12); got != wantComplete {
		t.Fatalf("complete dictionary = %q, want %q", got, wantComplete)
	}
	prefix := "<< /Type /XObject /Resources << /XObject << /Inner 6 0 R >> >>"
	wantPrefix := prefix + " /Length 12 >>"
	if got := formTestDictionaryWithLength(prefix, 12); got != wantPrefix {
		t.Fatalf("open dictionary prefix = %q, want %q", got, wantPrefix)
	}
	withString := "<< /Type /XObject /Note (literal >> marker) >>"
	wantString := "<< /Type /XObject /Note (literal >> marker) /Length 12 >>"
	if got := formTestDictionaryWithLength(withString, 12); got != wantString {
		t.Fatalf("dictionary with literal string = %q, want %q", got, wantString)
	}
	withHex := "<< /Type /XObject /ID <3C3C3E3E> >>"
	wantHex := "<< /Type /XObject /ID <3C3C3E3E> /Length 12 >>"
	if got := formTestDictionaryWithLength(withHex, 12); got != wantHex {
		t.Fatalf("dictionary with hex string = %q, want %q", got, wantHex)
	}
	withComment := "<< /Type /XObject % fake close >>\n/Subtype /Form >>"
	wantComment := "<< /Type /XObject % fake close >>\n/Subtype /Form /Length 12 >>"
	if got := formTestDictionaryWithLength(withComment, 12); got != wantComment {
		t.Fatalf("dictionary with comment = %q, want %q", got, wantComment)
	}
}

func formXObjectPDFForTest(formDictionary string, formPayload []byte) []byte {
	return formXObjectPDFForTestWithChildObject(formDictionary, formPayload, []byte("6 0 obj\n<< /Type /XObject /Subtype /Image /Length 0 >>\nstream\n\nendstream\nendobj\n"))
}

func formXObjectPDFForTestWithChildObject(formDictionary string, formPayload []byte, childObject []byte) []byte {
	return formXObjectPDFForTestWithChildObjects(formDictionary, formPayload, childObject)
}

func formXObjectPDFForTestWithChildObjects(formDictionary string, formPayload []byte, childObjects ...[]byte) []byte {
	return formXObjectPDFForTestWithPageContent("/Fm1 Do", formDictionary, formPayload, childObjects...)
}

func formXObjectPDFForTestWithPageContent(pageContentText string, formDictionary string, formPayload []byte, childObjects ...[]byte) []byte {
	pageContent := []byte(pageContentText)
	objects := [][]byte{
		[]byte("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"),
		[]byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 10 10] /Resources << /XObject << /Fm1 4 0 R /PageImage 6 0 R >> >> >>\nendobj\n"),
		[]byte("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 5 0 R >>\nendobj\n"),
	}
	formStream := bytes.NewBuffer(nil)
	dictionary := formTestDictionaryWithLength(formDictionary, len(formPayload))
	fmt.Fprintf(formStream, "4 0 obj\n%s\nstream\n", dictionary)
	formStream.Write(formPayload)
	formStream.WriteString("\nendstream\nendobj\n")
	contentStream := bytes.NewBuffer(nil)
	fmt.Fprintf(contentStream, "5 0 obj\n<< /Length %d >>\nstream\n", len(pageContent))
	contentStream.Write(pageContent)
	contentStream.WriteString("\nendstream\nendobj\n")
	objects = append(objects, formStream.Bytes(), contentStream.Bytes())
	objects = append(objects, childObjects...)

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

func TestParsePageFormXObjectDecodesStreamAndOwnResources(t *testing.T) {
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write([]byte("/Inner Do")); err != nil { t.Fatal(err) }
	if err := zw.Close(); err != nil { t.Fatal(err) }
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 20 10] /Matrix [1 0 0 1 3 4] /Resources << /XObject << /Inner 6 0 R >> >> /Filter /FlateDecode",
		compressed.Bytes(),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	if form.BBox.Min != (geometry.Point{X: 0, Y: 0}) || form.BBox.Max != (geometry.Point{X: 20, Y: 10}) {
		t.Fatalf("Form BBox = %+v", form.BBox)
	}
	if form.Matrix != (geometry.Matrix{A: 1, D: 1, E: 3, F: 4}) {
		t.Fatalf("Form Matrix = %+v", form.Matrix)
	}
	if form.DecodedBytes != len("/Inner Do") {
		t.Fatalf("decoded byte count = %d", form.DecodedBytes)
	}
	if len(form.Operations) != 1 || form.Operations[0].Name != "Do" || len(form.Operations[0].Operands) != 1 || string(form.Operations[0].Operands[0].Bytes) != "Inner" {
		t.Fatalf("Form operations = %+v", form.Operations)
	}
	if len(form.ResourceNames.XObjects) != 1 || form.ResourceNames.XObjects[0] != "Inner" {
		t.Fatalf("Form XObject resources = %+v", form.ResourceNames.XObjects)
	}
}

func TestParsePageFormXObjectInheritsPageResourcesAndDefaultMatrix(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [1 2 3 4]", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	if form.Matrix != geometry.Identity() {
		t.Fatalf("default Form Matrix = %+v, want identity", form.Matrix)
	}
	if len(form.ResourceNames.XObjects) != 2 || form.ResourceNames.XObjects[0] != "Fm1" || form.ResourceNames.XObjects[1] != "PageImage" {
		t.Fatalf("inherited XObject resources = %+v", form.ResourceNames.XObjects)
	}
}


func TestParsePageFormXObjectHonorsDecodedByteBudget(t *testing.T) {
	data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1]", []byte("q Q"))
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	_, err = doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{MaxDecodedBytes: 1})
	if !IsCode(err, ErrResourceLimit) {
		t.Fatalf("small decoded-byte budget error = %v, want resource limit", err)
	}
}

func TestParsePageFormXObjectRejectsInvalidBBoxAndSubtype(t *testing.T) {
	tests := []struct {
		name string
		dictionary string
	}{
		{name: "reversed BBox", dictionary: "<< /Type /XObject /Subtype /Form /BBox [0 0 1 -1]"},
		{name: "missing BBox", dictionary: "<< /Type /XObject /Subtype /Form"},
		{name: "wrong subtype", dictionary: "<< /Type /XObject /Subtype /Image /BBox [0 0 1 1]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := formXObjectPDFForTest(tt.dictionary, []byte("q Q"))
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil { t.Fatal(err) }
			defer doc.Close()
			_, err = doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
			if err == nil { t.Fatal("expected Form parsing error") }
		})
	}
}


func TestParsePageFormXObjectRetainsScopedResourcesForChildLookup(t *testing.T) {
	data := formXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()

	form, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	ref, err := resolveFormXObjectReference(doc.pdfState.objects, form.resources, "Inner")
	if err != nil { t.Fatal(err) }
	if ref.ObjectNumber != 6 {
		t.Fatalf("Form-local /Inner reference = %d, want object 6", ref.ObjectNumber)
	}
	if _, err := resolveFormXObjectReference(doc.pdfState.objects, form.resources, "PageImage"); !IsCode(err, ErrInvalidInput) {
		t.Fatalf("lookup outside Form's own resources = %v, want invalid input", err)
	}
}

func TestResolveFormXObjectReferenceRejectsInvalidResourceEntries(t *testing.T) {
	tests := []struct {
		name string
		resources syntax.Dictionary
		want ErrorCode
	}{
		{name: "missing category", resources: syntax.Dictionary{}, want: ErrMalformedPDF},
		{name: "wrong category type", resources: syntax.Dictionary{"XObject": syntax.Name("bad")}, want: ErrMalformedPDF},
		{name: "missing name", resources: syntax.Dictionary{"XObject": syntax.Dictionary{}}, want: ErrInvalidInput},
		{name: "direct object", resources: syntax.Dictionary{"XObject": syntax.Dictionary{"Inner": syntax.Name("not a reference")}}, want: ErrMalformedPDF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveFormXObjectReference(nil, tt.resources, "Inner")
			if !IsCode(err, tt.want) { t.Fatalf("lookup error = %v, want %s", err, tt.want) }
		})
	}
}


func TestFormXObjectPDFFixtureStartXRefPointsToGeneratedTable(t *testing.T) {
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 5 5] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
		[]byte("6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [1 2 3 4] /Length 0 >>\nstream\n\nendstream\nendobj\n"),
	)
	marker := []byte("startxref")
	index := bytes.LastIndex(data, marker)
	if index < 0 {
		t.Fatal("fixture has no startxref marker")
	}
	fields := bytes.Fields(data[index+len(marker):])
	if len(fields) == 0 {
		t.Fatal("fixture startxref has no offset")
	}
	offset, err := strconv.Atoi(string(fields[0]))
	if err != nil {
		t.Fatalf("fixture startxref offset %q: %v", fields[0], err)
	}
	if offset < 0 || offset >= len(data) {
		t.Fatalf("fixture startxref offset %d outside %d-byte file", offset, len(data))
	}
	if !bytes.HasPrefix(data[offset:], []byte("xref\n")) {
		end := offset + 24
		if end > len(data) {
			end = len(data)
		}
		t.Fatalf("fixture startxref points to %q, want classic xref table", data[offset:end])
	}
}

func TestParseFormChildXObjectUsesParentResourceScope(t *testing.T) {
	data := formXObjectPDFForTestWithChildObject(
		"<< /Type /XObject /Subtype /Form /BBox [0 0 5 5] /Resources << /XObject << /Inner 6 0 R >> >>",
		[]byte("/Inner Do"),
		[]byte("6 0 obj\n<< /Type /XObject /Subtype /Form /BBox [1 2 3 4] /Length 0 >>\nstream\n\nendstream\nendobj\n"),
	)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	parent, err := doc.ParsePageFormXObject(0, "Fm1", ContentParseOptions{})
	if err != nil { t.Fatal(err) }
	doc.mu.RLock()
	child, err := doc.parseFormChildXObjectLocked(context.Background(), parent, "Inner", ContentParseOptions{})
	doc.mu.RUnlock()
	if err != nil { t.Fatal(err) }
	if child.BBox.Min != (geometry.Point{X: 1, Y: 2}) || child.BBox.Max != (geometry.Point{X: 3, Y: 4}) { t.Fatalf("child Form BBox = %+v", child.BBox) }
	if len(child.ResourceNames.XObjects) != 1 || child.ResourceNames.XObjects[0] != "Inner" { t.Fatalf("child inherited resource names = %+v", child.ResourceNames.XObjects) }
}


func TestNormalizeIndexedLookupStream(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 20, 30, 40, 50, 60}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"),
			syntax.Name("DeviceRGB"),
			syntax.Number(1),
			syntax.Stream{
				Dictionary: syntax.Dictionary{"Filter": syntax.Name("FlateDecode")},
				Data: encoded.Bytes(),
			},
		},
	}
	if err := normalizeIndexedLookupStream(context.Background(), dictionary, 64, nil, nil); err != nil {
		t.Fatalf("normalize Indexed lookup: %v", err)
	}
	colorSpace := dictionary["ColorSpace"].(syntax.Array)
	palette, ok := colorSpace[3].(syntax.String)
	if !ok {
		t.Fatalf("lookup type = %T, want syntax.String", colorSpace[3])
	}
	if !bytes.Equal([]byte(palette), []byte{10, 20, 30, 40, 50, 60}) {
		t.Fatalf("palette = %v", []byte(palette))
	}
}

func TestNormalizeIndexedLookupStreamRejectsOversizedOutput(t *testing.T) {
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"),
			syntax.Name("DeviceRGB"),
			syntax.Number(1),
			syntax.Stream{Data: []byte{1, 2, 3, 4, 5, 6, 7}},
		},
	}
	if err := normalizeIndexedLookupStream(context.Background(), dictionary, 5, nil, nil); err == nil {
		t.Fatal("expected palette metadata budget error")
	}
}

func TestNormalizeIndexedLookupStreamHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"),
			syntax.Name("DeviceGray"),
			syntax.Number(0),
			syntax.Stream{Data: []byte{7}},
		},
	}
	if err := normalizeIndexedLookupStream(ctx, dictionary, 8, nil, nil); err == nil {
		t.Fatal("expected context cancellation")
	}
}


func TestApplyImageColorKeyMaskContextPreservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mask := syntax.Array{syntax.Number(0), syntax.Number(255), syntax.Number(0), syntax.Number(255), syntax.Number(0), syntax.Number(255)}
	spec := pdfimage.InlineSpec{Width: 1, Height: 1, Components: 3, BitsPerComponent: 8, RowBytes: 3}
	err := applyImageColorKeyMaskForDecode(ctx, mask, spec, []byte{1, 2, 3}, []byte{1, 2, 3, 255})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("color-key mask error = %v, want context.Canceled", err)
	}
}

func TestApplyImageColorKeyMask(t *testing.T) {
	spec := pdfimage.InlineSpec{Width: 3, Height: 1, BitsPerComponent: 8, Components: 3, ColorSpace: "DeviceRGB", RowBytes: 9, SampleBytes: 9}
	samples := []byte{
		10, 20, 30,
		40, 50, 60,
		70, 80, 90,
	}
	rgba := []byte{
		10, 20, 30, 255,
		40, 50, 60, 255,
		70, 80, 90, 255,
	}
	mask := syntax.Array{
		syntax.Number(40), syntax.Number(40),
		syntax.Number(50), syntax.Number(50),
		syntax.Number(60), syntax.Number(60),
	}
	if err := applyImageColorKeyMask(context.Background(), mask, spec, samples, rgba); err != nil {
		t.Fatal(err)
	}
	if rgba[3] != 255 || rgba[7] != 0 || rgba[11] != 255 {
		t.Fatalf("alpha values = %d, %d, %d; want 255, 0, 255", rgba[3], rgba[7], rgba[11])
	}
}

func TestApplyImageColorKeyMaskPackedSamples(t *testing.T) {
	spec := pdfimage.InlineSpec{Width: 4, Height: 1, BitsPerComponent: 2, Components: 1, ColorSpace: "DeviceGray", RowBytes: 1, SampleBytes: 1}
	samples := []byte{0b00011011}
	rgba := []byte{0, 0, 0, 255, 1, 1, 1, 255, 2, 2, 2, 255, 3, 3, 3, 255}
	mask := syntax.Array{syntax.Number(1), syntax.Number(2)}
	if err := applyImageColorKeyMask(context.Background(), mask, spec, samples, rgba); err != nil {
		t.Fatal(err)
	}
	if rgba[3] != 255 || rgba[7] != 0 || rgba[11] != 0 || rgba[15] != 255 {
		t.Fatalf("alpha values = %d, %d, %d, %d; want 255, 0, 0, 255", rgba[3], rgba[7], rgba[11], rgba[15])
	}
}

func TestApplyImageColorKeyMaskRejectsMalformedRanges(t *testing.T) {
	spec := pdfimage.InlineSpec{Width: 1, Height: 1, BitsPerComponent: 8, Components: 1, ColorSpace: "DeviceGray", RowBytes: 1, SampleBytes: 1}
	tests := []struct {
		name string
		mask syntax.Array
	}{
		{name: "wrong range count", mask: syntax.Array{syntax.Number(0)}},
		{name: "fractional bound", mask: syntax.Array{syntax.Number(0.5), syntax.Number(1)}},
		{name: "out of range", mask: syntax.Array{syntax.Number(0), syntax.Number(256)}},
		{name: "reversed", mask: syntax.Array{syntax.Number(2), syntax.Number(1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rgba := []byte{1, 2, 3, 255}
			if err := applyImageColorKeyMask(context.Background(), tt.mask, spec, []byte{1}, rgba); err == nil {
				t.Fatal("expected malformed color-key mask error")
			}
		})
	}
}


func TestDecodePageImageXObjectColorKeyMask(t *testing.T) {
	payload := []byte{0x12, 0x80, 0xf0}
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask [18 18 128 128 240 240]", payload)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(decoded.Pixels, []byte{0x12, 0x80, 0xf0, 0}) {
		t.Fatalf("color-key masked pixels = %v, want transparent source color", decoded.Pixels)
	}
}

func TestDecodePageImageXObjectColorKeyMaskKeepsNonmatchingPixels(t *testing.T) {
	payload := []byte{0x12, 0x80, 0xf0}
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask [0 0 0 0 0 0]", payload)
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if decoded.Pixels[3] != 255 {
		t.Fatalf("nonmatching pixel alpha = %d, want 255", decoded.Pixels[3])
	}
}


func TestDecodePageImageXObjectSoftMaskAlpha(t *testing.T) {
	maskPayload := []byte{0x40}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(decoded.Pixels, []byte{0x12, 0x80, 0xf0, 0x40}) {
		t.Fatalf("soft-masked pixels = %v, want alpha 64", decoded.Pixels)
	}
}

func TestDecodePageImageXObjectSoftMaskRejectsDimensionMismatch(t *testing.T) {
	maskPayload := []byte{0x80, 0x80}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); err == nil {
		t.Fatal("expected /SMask dimension mismatch error")
	}
}


func TestDecodePageImageXObjectSoftMask16Bit(t *testing.T) {
	maskPayload := []byte{0x80, 0x00}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 16 /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if decoded.Pixels[3] != 128 {
		t.Fatalf("16-bit soft mask alpha = %d, want 128", decoded.Pixels[3])
	}
}

func TestDecodePageImageXObjectSoftMaskAcceptsMatte(t *testing.T) {
	maskPayload := []byte{0x80}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1 1 1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{0, 2, 225, 128}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("Matte-restored pixels = %v, want %v", decoded.Pixels, want)
	}
}

func TestDecodePageImageXObjectSoftMaskOverridesColorKeyMask(t *testing.T) {
	maskPayload := []byte{0x80}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	// The color-key range matches every source component, but /SMask takes
	// precedence and therefore supplies the final alpha of 128.
	dictionary := "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Mask [0 255 0 255 0 255] /SMask 5 0 R"
	data := imageXObjectPDFForTest(dictionary, []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if decoded.Pixels[3] != 128 {
		t.Fatalf("/SMask alpha = %d, want 128 despite matching /Mask", decoded.Pixels[3])
	}
}

func TestDecodePageImageXObjectSoftMaskRejectsNestedMasks(t *testing.T) {
	for _, nested := range []string{"/Mask null", "/SMask null", "/ImageMask true"} {
		t.Run(nested, func(t *testing.T) {
			maskPayload := []byte{0x80}
			maskStream := bytes.NewBuffer(nil)
			fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 %s /Length %d >>\nstream\n", nested, len(maskPayload))
			maskStream.Write(maskPayload)
			maskStream.WriteString("\nendstream\nendobj\n")
			data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
			if err != nil { t.Fatal(err) }
			defer doc.Close()
			if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); err == nil {
				t.Fatalf("expected nested mask restriction for %s", nested)
			}
		})
	}
}

func TestDecodePageImageXObjectSoftMaskIgnoresUnrelatedSubtypeKey(t *testing.T) {
	maskPayload := []byte{0x80}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /S /Luminosity /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if decoded.Pixels[3] != 128 {
		t.Fatalf("soft mask output alpha = %d, want 128", decoded.Pixels[3])
	}
}

func TestDecodePageImageXObjectSoftMaskDecodeReversed(t *testing.T) {
	maskPayload := []byte{0x40}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Decode [1 0] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if got, want := decoded.Pixels[3], byte(191); got != want { t.Fatalf("reversed /Decode alpha = %d, want %d", got, want) }
}

func TestDecodePageImageXObjectSoftMaskUnsupportedFilterClassification(t *testing.T) {
	maskPayload := []byte{0x80}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	if _, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{}); !IsCode(err, ErrUnsupported) {
		t.Fatalf("unsupported /SMask filter error = %v, want ErrUnsupported", err)
	}
}

func TestDecodePageImageXObjectSoftMaskFlateDecode(t *testing.T) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write([]byte{0x80}); err != nil { t.Fatal(err) }
	if err := writer.Close(); err != nil { t.Fatal(err) }
	maskPayload := compressed.Bytes()
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{0x12, 0x80, 0xf0}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	if got, want := decoded.Pixels[3], byte(128); got != want { t.Fatalf("Flate soft mask alpha = %d, want %d", got, want) }
}


func TestValidateImageSoftMaskMatte(t *testing.T) {
	spec := pdfimage.InlineSpec{ColorSpace: "DeviceRGB", Components: 3}
	tests := []struct {
		name string
		raw syntax.Object
		wantErr bool
	}{
		{name: "valid RGB", raw: syntax.Array{syntax.Number(0), syntax.Number(0.5), syntax.Number(1)}},
		{name: "wrong component count", raw: syntax.Array{syntax.Number(0), syntax.Number(1)}, wantErr: true},
		{name: "out of range", raw: syntax.Array{syntax.Number(0), syntax.Number(1.01), syntax.Number(1)}, wantErr: true},
		{name: "negative", raw: syntax.Array{syntax.Number(0), syntax.Number(-0.01), syntax.Number(1)}, wantErr: true},
		{name: "non-number", raw: syntax.Array{syntax.Number(0), syntax.Name("Bad"), syntax.Number(1)}, wantErr: true},
		{name: "not an array", raw: syntax.Number(1), wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateImageSoftMaskMatte(test.raw, spec)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateImageSoftMaskMatte() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestValidateImageSoftMaskMatteRejectsUnsupportedColorSpace(t *testing.T) {
	spec := pdfimage.InlineSpec{ColorSpace: "Indexed", Components: 1}
	err := validateImageSoftMaskMatte(syntax.Array{syntax.Number(0)}, spec)
	if !IsCode(err, ErrUnsupported) {
		t.Fatalf("Matte error = %v, want ErrUnsupported", err)
	}
}


func TestDecodePageImageXObjectSoftMaskMatteRestoresDeviceRGB(t *testing.T) {
	maskPayload := []byte{128}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1 1 1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{230, 179, 153}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{205, 104, 52, 128}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("Matte-restored RGB = %v, want %v", decoded.Pixels, want)
	}
}

func TestDecodePageImageXObjectSoftMaskMatteRestoresDeviceGray(t *testing.T) {
	maskPayload := []byte{128}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /SMask 5 0 R", []byte{192}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{129, 129, 129, 128}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("Matte-restored Gray = %v, want %v", decoded.Pixels, want)
	}
}

func TestDecodePageImageXObjectSoftMaskMatteAlphaZeroAvoidsDivision(t *testing.T) {
	maskPayload := []byte{0}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1 1 1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask 5 0 R", []byte{255, 255, 255}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{0, 0, 0, 0}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("zero-alpha Matte pixels = %v, want %v", decoded.Pixels, want)
	}
}


func TestDecodePageImageXObjectSoftMaskMatteRestoresDeviceCMYK(t *testing.T) {
	maskPayload := []byte{128}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1 1 1 1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceCMYK /BitsPerComponent 8 /SMask 5 0 R", []byte{153, 166, 179, 140}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{177, 151, 126, 128}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("Matte-restored CMYK = %v, want %v", decoded.Pixels, want)
	}
}

func TestDecodePageImageXObjectSoftMaskMatteRestores16BitRGB(t *testing.T) {
	maskPayload := []byte{128}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1 1 1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest("<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 16 /SMask 5 0 R", []byte{230, 230, 179, 179, 153, 153}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{205, 104, 52, 128}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("16-bit Matte-restored RGB = %v, want %v", decoded.Pixels, want)
	}
}


func TestDecodePageImageXObjectSoftMaskMatteUsesParentDecodeAndPixelOffsets(t *testing.T) {
	maskPayload := []byte{128, 128}
	maskStream := bytes.NewBuffer(nil)
	fmt.Fprintf(maskStream, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Matte [1 1 1] /Length %d >>\nstream\n", len(maskPayload))
	maskStream.Write(maskPayload)
	maskStream.WriteString("\nendstream\nendobj\n")
	dictionary := "<< /Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Decode [1 0 1 0 1 0] /SMask 5 0 R"
	data := imageXObjectPDFForTest(dictionary, []byte{25, 76, 102, 51, 127, 191}, maskStream.Bytes())
	doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{})
	if err != nil { t.Fatal(err) }
	defer doc.Close()
	decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
	if err != nil { t.Fatal(err) }
	want := []byte{205, 104, 52, 128, 153, 2, 0, 128}
	if !bytes.Equal(decoded.Pixels, want) {
		t.Fatalf("Matte-restored multi-pixel RGB = %v, want %v", decoded.Pixels, want)
	}
}


func TestClassifyImageColorSpaceErrorPreservesCancellationAndBudget(t *testing.T) {
	parseErr := fmt.Errorf("invalid indexed lookup")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := classifyImageColorSpaceError(ctx, parseErr); !errors.Is(got, context.Canceled) {
		t.Fatalf("canceled color-space error = %v, want context.Canceled", got)
	}

	budgetErr := &Error{Code: ErrResourceLimit, Stage: "budget", Op: "reserve"}
	if got := classifyImageColorSpaceError(context.Background(), budgetErr); got != budgetErr {
		t.Fatalf("budget error = %v, want original resource-limit error", got)
	}

	unsupportedErr := wrapError(ErrUnsupported, "image-filter", "normalizeIndexedLookupStream", fmt.Errorf("unsupported filter"))
	if got := classifyImageColorSpaceError(context.Background(), unsupportedErr); got != unsupportedErr {
		t.Fatalf("unsupported error = %v, want original unsupported error", got)
	}

	got := classifyImageColorSpaceError(context.Background(), parseErr)
	if !IsCode(got, ErrMalformedPDF) {
		t.Fatalf("malformed color-space error = %v, want ErrMalformedPDF", got)
	}
}

func TestNormalizeIndexedLookupStreamPreservesUnsupportedClassification(t *testing.T) {
	tests := []struct {
		name       string
		colorSpace syntax.Array
	}{
		{
			name: "unsupported base color space",
			colorSpace: syntax.Array{syntax.Name("Indexed"), syntax.Name("Separation"), syntax.Number(0), syntax.Stream{Data: []byte{0}}},
		},
		{
			name: "unsupported lookup filter",
			colorSpace: syntax.Array{syntax.Name("Indexed"), syntax.Name("DeviceGray"), syntax.Number(0), syntax.Stream{Dictionary: syntax.Dictionary{"Filter": syntax.Name("DCTDecode")}, Data: []byte{0}}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dictionary := syntax.Dictionary{"ColorSpace": test.colorSpace}
			err := normalizeIndexedLookupStream(context.Background(), dictionary, 8, nil, nil)
			if !IsCode(err, ErrUnsupported) {
				t.Fatalf("normalize error = %v, want ErrUnsupported", err)
			}
		})
	}
}

func TestNormalizeIndexedLookupStreamUsesDecodedBudgetLease(t *testing.T) {
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"),
			syntax.Name("DeviceGray"),
			syntax.Number(1),
			syntax.Stream{Data: []byte{10, 20}},
		},
	}
	var used int64
	var peak int64
	reserve := func(size int64) (func(), error) {
		used += size
		if used > peak { peak = used }
		return func() { used -= size }, nil
	}
	var release func()
	if err := normalizeIndexedLookupStream(context.Background(), dictionary, 8, reserve, &release); err != nil {
		t.Fatalf("normalize Indexed lookup: %v", err)
	}
	if peak != 2 {
		t.Fatalf("peak decoded-byte reservation = %d, want 2", peak)
	}
	if used != 2 {
		t.Fatalf("decoded-byte reservation while palette is retained = %d, want 2", used)
	}
	if release == nil {
		t.Fatal("palette lease release function is nil")
	}
	release()
	if used != 0 {
		t.Fatalf("decoded-byte reservation after palette release = %d, want 0", used)
	}
}


type cancelAfterIndexedLookupChecks struct {
	context.Context
	checks int
	cancelAt int
}

func (c *cancelAfterIndexedLookupChecks) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}


func TestValidateImageDecodeParametersRejectsEmptyArrayForFilters(t *testing.T) {
	filters := []content.Filter{{Name: "FlateDecode"}}
	if err := validateImageDecodeParameters(filters, syntax.Array{}); err == nil {
		t.Fatal("expected empty /DecodeParms array to be rejected for one filter")
	}
}

func TestValidateImageDecodeParametersAcceptsNullEntryForFilter(t *testing.T) {
	filters := []content.Filter{{Name: "FlateDecode"}}
	if err := validateImageDecodeParameters(filters, syntax.Array{syntax.Null{}}); err != nil {
		t.Fatalf("validate null /DecodeParms entry: %v", err)
	}
}

func TestValidateImageDecodeParametersRejectsMismatchedArrayLength(t *testing.T) {
	filters := []content.Filter{{Name: "FlateDecode"}, {Name: "ASCII85Decode"}}
	for _, parameters := range []syntax.Array{
		{syntax.Null{}},
		{syntax.Null{}, syntax.Null{}, syntax.Null{}},
	} {
		if err := validateImageDecodeParameters(filters, parameters); err == nil {
			t.Fatalf("expected /DecodeParms length %d to be rejected for %d filters", len(parameters), len(filters))
		}
	}
}


func TestNormalizeIndexedLookupStreamReleasesLeaseOnLengthMismatch(t *testing.T) {
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"), syntax.Name("DeviceGray"), syntax.Number(1),
			syntax.Stream{Data: []byte{10}},
		},
	}
	var used int64
	var held func()
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { used -= size }, nil
	}
	if err := normalizeIndexedLookupStream(context.Background(), dictionary, 8, reserve, &held); err == nil {
		t.Fatal("expected decoded palette length mismatch")
	}
	if used != 0 {
		t.Fatalf("decoded-byte reservation after length mismatch = %d, want 0", used)
	}
	if held != nil {
		t.Fatal("palette lease transferred despite length mismatch")
	}
}

func TestNormalizeIndexedLookupStreamReleasesLeaseOnCancellation(t *testing.T) {
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"), syntax.Name("DeviceGray"), syntax.Number(1),
			syntax.Stream{Data: []byte{10, 20}},
		},
	}
	var used int64
	var held func()
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { used -= size }, nil
	}
	ctx := &cancelAfterIndexedLookupChecks{Context: context.Background(), cancelAt: 2}
	if err := normalizeIndexedLookupStream(ctx, dictionary, 8, reserve, &held); err != context.Canceled {
		t.Fatalf("normalize error = %v, want context.Canceled", err)
	}
	if used != 0 {
		t.Fatalf("decoded-byte reservation after cancellation = %d, want 0", used)
	}
	if held != nil {
		t.Fatal("palette lease transferred after cancellation")
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want 2", ctx.checks)
	}
}

func TestNormalizeIndexedLookupStreamRejectsCanceledContextBeforeReserve(t *testing.T) {
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"), syntax.Name("DeviceGray"), syntax.Number(1),
			syntax.Stream{Data: []byte{10, 20}},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reserveCalls := 0
	reserve := func(int64) (func(), error) {
		reserveCalls++
		return func() {}, nil
	}
	if err := normalizeIndexedLookupStream(ctx, dictionary, 8, reserve, nil); err != context.Canceled {
		t.Fatalf("normalize error = %v, want context.Canceled", err)
	}
	if reserveCalls != 0 {
		t.Fatalf("reservation calls = %d, want 0", reserveCalls)
	}
}


func TestNormalizeIndexedLookupStreamReleasesLeaseOnFlateChecksumError(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 20}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	corrupt := append([]byte(nil), encoded.Bytes()...)
	corrupt[len(corrupt)-1] ^= 0xff
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"), syntax.Name("DeviceGray"), syntax.Number(1),
			syntax.Stream{Dictionary: syntax.Dictionary{"Filter": syntax.Name("FlateDecode")}, Data: corrupt},
		},
	}
	var used int64
	var held func()
	reserve := func(size int64) (func(), error) {
		used += size
		return func() { used -= size }, nil
	}
	if err := normalizeIndexedLookupStream(context.Background(), dictionary, 8, reserve, &held); err == nil {
		t.Fatal("expected Flate checksum error")
	}
	if used != 0 {
		t.Fatalf("decoded-byte reservation after Flate error = %d, want 0", used)
	}
	if held != nil {
		t.Fatal("palette lease transferred after Flate error")
	}
}

func TestNormalizeIndexedLookupStreamPreservesResourceLimitClassification(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write([]byte{10, 20}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	dictionary := syntax.Dictionary{
		"ColorSpace": syntax.Array{
			syntax.Name("Indexed"), syntax.Name("DeviceGray"), syntax.Number(1),
			syntax.Stream{Dictionary: syntax.Dictionary{"Filter": syntax.Name("FlateDecode")}, Data: encoded.Bytes()},
		},
	}
	reserve := func(int64) (func(), error) {
		return nil, wrapError(ErrResourceLimit, "test", "reserve", fmt.Errorf("decoded-byte budget exhausted"))
	}
	if err := normalizeIndexedLookupStream(context.Background(), dictionary, 8, reserve, nil); !IsCode(err, ErrResourceLimit) {
		t.Fatalf("normalize error = %v, want resource-limit classification", err)
	}
}



func TestDecodePageImageXObjectRetainsIndexedPaletteLeaseDuringSampleDecode(t *testing.T) {
	palette := []byte{10, 20, 30, 40, 50, 60}
	paletteStream := bytes.NewBuffer(nil)
	fmt.Fprintf(paletteStream, "5 0 obj\n<< /Length %d >>\nstream\n", len(palette))
	paletteStream.Write(palette)
	paletteStream.WriteString("\nendstream\nendobj\n")
	data := imageXObjectPDFForTest(
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace [/Indexed /DeviceRGB 1 5 0 R] /BitsPerComponent 8",
		[]byte{1},
		paletteStream.Bytes(),
	)

	tests := []struct {
		name            string
		maxDecodedBytes int64
		wantErr         bool
	}{
		{name: "palette lease blocks parent samples", maxDecodedBytes: 6, wantErr: true},
		{name: "combined palette and sample budget", maxDecodedBytes: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{
				Limits: Limits{MaxDecodedBytes: tt.maxDecodedBytes},
			})
			if err != nil {
				t.Fatalf("OpenPDF: %v", err)
			}
			defer doc.Close()

			decoded, err := doc.DecodePageImageXObject(0, "Im1", ImageXObjectOptions{})
			if tt.wantErr {
				if !IsCode(err, ErrResourceLimit) {
					t.Fatalf("DecodePageImageXObject error = %v, want resource limit", err)
				}
			} else {
				if err != nil {
					t.Fatalf("DecodePageImageXObject: %v", err)
				}
				want := []byte{40, 50, 60, 255}
				if !bytes.Equal(decoded.Pixels, want) {
					t.Fatalf("decoded pixels = %v, want %v", decoded.Pixels, want)
				}
			}
			if got := doc.budget.Used("decoded_bytes"); got != 0 {
				t.Fatalf("decoded-byte budget after image decode = %d, want 0", got)
			}
		})
	}
}
