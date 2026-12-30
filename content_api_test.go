package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestPublicContentValueTransfersOwnedNameAndStringBytes(t *testing.T) {
	name := syntax.Name([]byte("resource-name"))
	convertedName, err := publicContentValue(name)
	if err != nil {
		t.Fatal(err)
	}
	if convertedName.Kind != ContentName || string(convertedName.Bytes) != string(name) {
		t.Fatalf("converted name = %#v", convertedName)
	}
	if len(name) > 0 && &convertedName.Bytes[0] != &name[0] {
		t.Fatal("name bytes were copied instead of transferring parser-owned storage")
	}

	text := syntax.String([]byte("large text operand"))
	convertedText, err := publicContentValue(text)
	if err != nil {
		t.Fatal(err)
	}
	if convertedText.Kind != ContentString || string(convertedText.Bytes) != string(text) {
		t.Fatalf("converted string = %#v", convertedText)
	}
	if len(text) > 0 && &convertedText.Bytes[0] != &text[0] {
		t.Fatal("string bytes were copied instead of transferring parser-owned storage")
	}
}
