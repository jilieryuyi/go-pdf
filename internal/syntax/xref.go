package syntax

import (
	"fmt"
	"math"
	"strconv"
)

// XRefEntryKind describes a classic cross-reference table record.
type XRefEntryKind uint8

const (
	XRefFree XRefEntryKind = iota
	XRefInUse
)

// XRefEntry locates an indirect object in the source file.
type XRefEntry struct {
	Kind       XRefEntryKind
	Offset     uint64
	Generation uint16
}

// XRefTable is one traditional (non-stream) cross-reference section.
type XRefTable struct {
	Entries      map[uint32]XRefEntry
	Trailer      Dictionary
	Offset       int
	TrailerOffset int
}

type XRefOptions struct {
	Parser     ParserOptions
	MaxEntries int
}

// ParseXRefTable parses a traditional xref table beginning at data's first
// non-whitespace token. XRef streams and /Prev chaining are handled separately.
func ParseXRefTable(data []byte, opts XRefOptions) (XRefTable, error) {
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = 2_000_000
	}
	lexer := NewLexer(data, opts.Parser.Lexer)
	first, err := lexer.Next()
	if err != nil {
		return XRefTable{}, err
	}
	if first.Kind != TokenKeyword || string(first.Raw) != "xref" {
		return XRefTable{}, fmt.Errorf("expected xref keyword at byte %d", first.Offset)
	}
	result := XRefTable{Entries: make(map[uint32]XRefEntry), Offset: first.Offset}
	for {
		tok, err := lexer.Next()
		if err != nil {
			return XRefTable{}, err
		}
		if tok.Kind == TokenKeyword && string(tok.Raw) == "trailer" {
			result.TrailerOffset = tok.Offset
			parser := NewParser(data[tok.End:], opts.Parser)
			value, parseErr := parser.parse(0)
			if parseErr != nil {
				return XRefTable{}, fmt.Errorf("trailer at byte %d: %w", tok.Offset, parseErr)
			}
			trailer, ok := value.(Dictionary)
			if !ok {
				return XRefTable{}, fmt.Errorf("trailer at byte %d must be a dictionary", tok.Offset)
			}
			result.Trailer = trailer
			return result, nil
		}
		if !isIntegerToken(tok) || tok.Number < 0 || tok.Number > math.MaxUint32 {
			return XRefTable{}, fmt.Errorf("expected xref subsection start or trailer at byte %d", tok.Offset)
		}
		startObject := uint64(tok.Number)
		countToken, err := lexer.Next()
		if err != nil {
			return XRefTable{}, err
		}
		if !isIntegerToken(countToken) || countToken.Number < 0 || countToken.Number > float64(opts.MaxEntries) {
			return XRefTable{}, fmt.Errorf("invalid xref subsection count at byte %d", countToken.Offset)
		}
		count := uint64(countToken.Number)
		if startObject+count > uint64(math.MaxUint32)+1 {
			return XRefTable{}, fmt.Errorf("xref subsection object range overflows uint32 at byte %d", tok.Offset)
		}
		if uint64(len(result.Entries))+count > uint64(opts.MaxEntries) {
			return XRefTable{}, fmt.Errorf("xref entry budget exceeds %d", opts.MaxEntries)
		}
		for i := uint64(0); i < count; i++ {
			offsetToken, e := lexer.Next()
			if e != nil {
				return XRefTable{}, e
			}
			generationToken, e := lexer.Next()
			if e != nil {
				return XRefTable{}, e
			}
			statusToken, e := lexer.Next()
			if e != nil {
				return XRefTable{}, e
			}
			if !isIntegerToken(offsetToken) || offsetToken.Number < 0 {
				return XRefTable{}, fmt.Errorf("invalid xref offset at byte %d", offsetToken.Offset)
			}
			offset, e := strconv.ParseUint(string(offsetToken.Raw), 10, 64)
			if e != nil {
				return XRefTable{}, fmt.Errorf("invalid xref offset at byte %d: %w", offsetToken.Offset, e)
			}
			if !isIntegerToken(generationToken) || generationToken.Number < 0 || generationToken.Number > math.MaxUint16 {
				return XRefTable{}, fmt.Errorf("invalid xref generation at byte %d", generationToken.Offset)
			}
			entry := XRefEntry{Offset: offset, Generation: uint16(generationToken.Number)}
			if statusToken.Kind != TokenKeyword {
				return XRefTable{}, fmt.Errorf("invalid xref entry status at byte %d", statusToken.Offset)
			}
			switch string(statusToken.Raw) {
			case "n":
				entry.Kind = XRefInUse
			case "f":
				entry.Kind = XRefFree
			default:
				return XRefTable{}, fmt.Errorf("invalid xref entry status at byte %d", statusToken.Offset)
			}
			objectNumber := uint32(startObject + i)
			if _, exists := result.Entries[objectNumber]; exists {
				return XRefTable{}, fmt.Errorf("duplicate xref object number %d", objectNumber)
			}
			result.Entries[objectNumber] = entry
		}
	}
}
