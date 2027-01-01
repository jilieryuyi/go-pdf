package syntax

import (
	"bytes"
	"compress/zlib"
	"context"
	"testing"
)

// FuzzDecodeObjectStreamDataContext exercises the bounded object-stream
// decoder with arbitrary encoded bytes and filter/parameter combinations.
func FuzzDecodeObjectStreamDataContext(f *testing.F) {
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	_, _ = writer.Write([]byte("5 0 42"))
	_ = writer.Close()

	f.Add([]byte("5 0 42"), uint8(0))
	f.Add(compressed.Bytes(), uint8(1))
	f.Add([]byte{0xff, 0x00, 0x01}, uint8(1))
	f.Add([]byte("5 0 42"), uint8(2))
	f.Add(compressed.Bytes(), uint8(3))

	f.Fuzz(func(t *testing.T, data []byte, mode uint8) {
		const (
			maxInput  = 64 << 10
			maxOutput = 64 << 10
		)
		if len(data) > maxInput {
			t.Skip()
		}

		stream := Stream{Data: data}
		switch mode % 4 {
		case 0:
			// Unfiltered object streams exercise the direct bounded path.
		case 1:
			stream.Dictionary = Dictionary{"Filter": Name("FlateDecode")}
		case 2:
			stream.Dictionary = Dictionary{"Filter": Name("UnsupportedFilter")}
		case 3:
			stream.Dictionary = Dictionary{
				"Filter":      Name("FlateDecode"),
				"DecodeParms": Dictionary{"EarlyChange": Number(1)},
			}
		}

		_, _ = decodeObjectStreamDataContext(context.Background(), stream, maxOutput)
	})
}
