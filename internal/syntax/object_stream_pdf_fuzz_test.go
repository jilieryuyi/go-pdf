package syntax

import (
	"strconv"
	"testing"
)

// FuzzParseObjectStreamPDFObject exercises object-stream metadata and member
// headers through the real indirect-object parser before bounded member parsing.
func FuzzParseObjectStreamPDFObject(f *testing.F) {
	f.Add([]byte("5 0 42"), []byte("1"), []byte("4"))
	f.Add([]byte("5 0 6 4 null true"), []byte("2"), []byte("8"))
	f.Add([]byte("5 0 5 4 42 null"), []byte("2"), []byte("8"))
	f.Add([]byte("5 0 6 0 42 null"), []byte("2"), []byte("8"))
	f.Add([]byte("5 0 42"), []byte("1.00000000000000001"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("-1"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("1e0"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("4294967296"), []byte("4"))
	f.Add([]byte("5 0 42"), []byte("1"), []byte("4.00000000000000001"))
	f.Add([]byte("5 0 42"), []byte("1"), []byte("-1"))
	f.Add([]byte("5 0 42"), []byte("1"), []byte("1e2"))
	f.Add([]byte("5"), []byte("1"), []byte("4"))

	f.Fuzz(func(t *testing.T, data, nToken, firstToken []byte) {
		const (
			maxPayload = 64 << 10
			maxToken   = 32
		)
		if len(data) > maxPayload || len(nToken) == 0 || len(nToken) > maxToken ||
			len(firstToken) == 0 || len(firstToken) > maxToken {
			t.Skip()
		}

		src := make([]byte, 0, len(data)+len(nToken)+len(firstToken)+96)
		src = append(src, []byte("1 0 obj << /Type /ObjStm /N ")...)
		src = append(src, nToken...)
		src = append(src, []byte(" /First ")...)
		src = append(src, firstToken...)
		src = append(src, []byte(" /Length ")...)
		src = append(src, []byte(strconv.Itoa(len(data)))...)
		src = append(src, []byte(" >>\nstream\n")...)
		src = append(src, data...)
		src = append(src, []byte("\nendstream\nendobj")...)

		object, err := ParseIndirectObject(src, ParserOptions{})
		if err != nil {
			return
		}
		stream, ok := object.Value.(Stream)
		if !ok {
			return
		}
		_, _ = parseObjectStreamDecoded(stream, stream.Data, 5, 0, ObjectStreamOptions{
			MaxObjects:      16,
			MaxDecodedBytes: maxPayload,
		})
	})
}
