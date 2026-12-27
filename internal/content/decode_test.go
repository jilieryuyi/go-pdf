package content

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"testing"
)

func TestDecodeASCIIHex(t *testing.T) {
	got, err := Decode([]byte("61 62 6>"), []Filter{{Name:"ASCIIHexDecode"}}, 16)
	if err != nil { t.Fatal(err) }
	if string(got) != "ab`" { t.Fatalf("decoded = %q", got) }
}

func TestDecodeASCII85(t *testing.T) {
	input := []byte("Hello world!")
	encoded := make([]byte, ascii85.MaxEncodedLen(len(input)))
	n := ascii85.Encode(encoded, input)
	encoded = append(encoded[:n], '~', '>')
	got, err := Decode(encoded, []Filter{{Name:"ASCII85Decode"}}, 64)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(got, input) { t.Fatalf("decoded = %q", got) }
}

func TestDecodeFlateAndBudget(t *testing.T) {
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	_, _ = writer.Write([]byte("bounded payload"))
	if err := writer.Close(); err != nil { t.Fatal(err) }
	got, err := Decode(encoded.Bytes(), []Filter{{Name:"FlateDecode"}}, 64)
	if err != nil { t.Fatal(err) }
	if string(got) != "bounded payload" { t.Fatalf("decoded = %q", got) }
	if _, err := Decode(encoded.Bytes(), []Filter{{Name:"FlateDecode"}}, 4); err == nil { t.Fatal("expected decoded-byte budget error") }
}

func TestDecodePredictors(t *testing.T) {
	tests := []struct {
		name string
		input []byte
		filter Filter
		want []byte
	}{
		{"TIFF", []byte{1,1,1}, Filter{Predictor:2,Colors:1,Columns:3,BitsPerComponent:8}, []byte{1,2,3}},
		{"PNG fixed Sub", []byte{10,10,10}, Filter{Predictor:11,Colors:1,Columns:3,BitsPerComponent:8}, []byte{10,20,30}},
		{"PNG optimum Sub", []byte{1,10,10,10}, Filter{Predictor:15,Colors:1,Columns:3,BitsPerComponent:8}, []byte{10,20,30}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := applyPredictor(test.input, test.filter)
			if err != nil { t.Fatal(err) }
			if !bytes.Equal(got, test.want) { t.Fatalf("decoded %v, want %v", got, test.want) }
		})
	}
}

func TestDecodeRejectsMalformedAndUnsupportedFilters(t *testing.T) {
	if _, err := Decode([]byte("61"), []Filter{{Name:"ASCIIHexDecode"}}, 16); err == nil { t.Fatal("expected missing ASCIIHex terminator") }
	if _, err := Decode([]byte("61>junk"), []Filter{{Name:"ASCIIHexDecode"}}, 16); err == nil { t.Fatal("expected trailing ASCIIHex data rejection") }
	if _, err := Decode([]byte("61>junk"), []Filter{{Name:"ASCII85Decode"}}, 16); err == nil { t.Fatal("expected missing ASCII85 terminator rejection") }
	if _, err := Decode([]byte("data"), []Filter{{Name:"LZWDecode"}}, 16); err == nil { t.Fatal("expected unsupported filter") }
	if _, err := Decode([]byte("data"), nil, 0); err == nil { t.Fatal("expected invalid budget") }
}
