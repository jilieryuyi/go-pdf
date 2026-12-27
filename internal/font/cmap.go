// Package font implements bounded PDF font encoding and CMap primitives.
package font

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf16"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// CMapOptions bounds parsing of an untrusted CMap program.
type CMapOptions struct {
	MaxInputBytes  int
	MaxEntries     int
	MaxArrayItems  int
	MaxCodeBytes   int
}

// CMapCodeSpace describes one inclusive source-code interval.
type CMapCodeSpace struct {
	Low  []byte
	High []byte
}

type unicodeRange struct {
	low, high string
	start     []byte
	array     []string
}

type cidRange struct {
	low, high string
	start     uint32
}

// CMap stores source-code mappings without expanding range mappings.
// Its exported methods are read-only; parsed byte slices are owned by the CMap.
type CMap struct {
	name           string
	baseName       string
	writingMode    int
	writingModeSet bool
	codeSpaces     []CMapCodeSpace
	unicode        map[string]string
	uRanges        []unicodeRange
	cids           map[string]uint32
	cidRanges      []cidRange
}

// Name returns the CMap's CMapName, if present.
func (c *CMap) Name() string {
	if c == nil { return "" }
	return c.name
}

// BaseName returns the name supplied to usecmap. Base maps are deliberately
// not resolved implicitly; callers must provide an explicit trusted resolver.
func (c *CMap) BaseName() string {
	if c == nil { return "" }
	return c.baseName
}

// WritingMode returns the CMap writing mode: 0 for horizontal or 1 for vertical.
// CMaps without an explicit /WMode entry use the PDF default of horizontal.
func (c *CMap) WritingMode() int {
	if c == nil {
		return 0
	}
	return c.writingMode
}

// IsVertical reports whether this CMap uses vertical writing mode.
func (c *CMap) IsVertical() bool {
	return c.WritingMode() == 1
}

// CodeSpaces returns a defensive copy of the source-code ranges.
func (c *CMap) CodeSpaces() []CMapCodeSpace {
	if c == nil { return nil }
	out := make([]CMapCodeSpace, len(c.codeSpaces))
	for i, r := range c.codeSpaces {
		out[i] = CMapCodeSpace{Low: append([]byte(nil), r.Low...), High: append([]byte(nil), r.High...)}
	}
	return out
}

// MatchCode reports whether code has a length and value accepted by a codespace.
func (c *CMap) MatchCode(code []byte) bool {
	if c == nil || len(code) == 0 { return false }
	for _, r := range c.codeSpaces {
		if len(code) == len(r.Low) && bytes.Compare(code, r.Low) >= 0 && bytes.Compare(code, r.High) <= 0 {
			return true
		}
	}
	return false
}

// ReadCode reads the first source code from data using the longest matching
// codespace. It returns a copy so callers do not retain the input buffer.
func (c *CMap) ReadCode(data []byte) ([]byte, int, bool) {
	if c == nil { return nil, 0, false }
	max := 0
	for _, r := range c.codeSpaces { if len(r.Low) > max { max = len(r.Low) } }
	if max > len(data) { max = len(data) }
	for n := max; n > 0; n-- {
		if c.MatchCode(data[:n]) { return append([]byte(nil), data[:n]...), n, true }
	}
	return nil, 0, false
}

// LookupUnicode resolves a source code through bfchar/bfrange mappings.
func (c *CMap) LookupUnicode(code []byte) (string, bool) {
	if c == nil || !c.MatchCode(code) { return "", false }
	if value, ok := c.unicode[string(code)]; ok { return value, true }
	key := string(code)
	i := sort.Search(len(c.uRanges), func(i int) bool {
		return len(c.uRanges[i].low) > len(key) || (len(c.uRanges[i].low) == len(key) && c.uRanges[i].low >= key)
	})
	for _, index := range []int{i-1, i} {
		if index < 0 || index >= len(c.uRanges) { continue }
		r := c.uRanges[index]
		if len(key) != len(r.low) || key < r.low || key > r.high { continue }
		offset := codeOffset(key, r.low)
		if r.array != nil {
			if offset < uint64(len(r.array)) { return r.array[offset], true }
			return "", false
		}
		value, ok := incrementBytes(r.start, offset)
		if !ok { return "", false }
		return decodeUTF16BE(value)
	}
	return "", false
}

// LookupCID resolves a source code through cidchar/cidrange mappings.
func (c *CMap) LookupCID(code []byte) (uint32, bool) {
	if c == nil || !c.MatchCode(code) { return 0, false }
	if value, ok := c.cids[string(code)]; ok { return value, true }
	key := string(code)
	i := sort.Search(len(c.cidRanges), func(i int) bool {
		return len(c.cidRanges[i].low) > len(key) || (len(c.cidRanges[i].low) == len(key) && c.cidRanges[i].low >= key)
	})
	for _, index := range []int{i-1, i} {
		if index < 0 || index >= len(c.cidRanges) { continue }
		r := c.cidRanges[index]
		if len(key) != len(r.low) || key < r.low || key > r.high { continue }
		offset := codeOffset(key, r.low)
		if offset > uint64(^uint32(0)-r.start) { return 0, false }
		return r.start + uint32(offset), true
	}
	return 0, false
}

func codeOffset(code, low string) uint64 {
	// Fixed-width big-endian subtraction preserves borrows across bytes.
	var a, b uint64
	for i := 0; i < len(code); i++ { a = a<<8 | uint64(code[i]); b = b<<8 | uint64(low[i]) }
	return a-b
}

func incrementBytes(start []byte, offset uint64) ([]byte, bool) {
	out := append([]byte(nil), start...)
	for i := len(out)-1; i >= 0 && offset != 0; i-- {
		sum := uint64(out[i]) + (offset & 0xff)
		out[i] = byte(sum)
		offset = (offset >> 8) + (sum >> 8)
	}
	return out, offset == 0
}

func decodeUTF16BE(data []byte) (string, bool) {
	if len(data) == 0 || len(data)%2 != 0 { return "", false }
	units := make([]uint16, len(data)/2)
	for i := range units { units[i] = binary.BigEndian.Uint16(data[i*2:]) }
	for i := 0; i < len(units); i++ {
		if units[i] >= 0xD800 && units[i] <= 0xDBFF {
			if i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF { return "", false }
			i++
		} else if units[i] >= 0xDC00 && units[i] <= 0xDFFF { return "", false }
	}
	return string(utf16.Decode(units)), true
}

// ParseCMap parses the supported declarative CMap subset. Range records remain
// compact; only explicit bfrange arrays are stored per element, under a limit.
func ParseCMap(data []byte, opts CMapOptions) (*CMap, error) {
	if opts.MaxInputBytes <= 0 { opts.MaxInputBytes = 16 << 20 }
	if opts.MaxEntries <= 0 { opts.MaxEntries = 1 << 20 }
	if opts.MaxArrayItems <= 0 { opts.MaxArrayItems = 1 << 16 }
	if opts.MaxCodeBytes <= 0 { opts.MaxCodeBytes = 4 }
	if opts.MaxCodeBytes > 4 { return nil, fmt.Errorf("CMap maximum code length cannot exceed 4") }
	if len(data) > opts.MaxInputBytes { return nil, fmt.Errorf("CMap input exceeds limit %d", opts.MaxInputBytes) }
	lexer := syntax.NewLexer(data, syntax.LexerOptions{MaxTokenBytes: opts.MaxInputBytes})
	c := &CMap{unicode: make(map[string]string), cids: make(map[string]uint32)}
	var previous syntax.Token
	total := 0
	for {
		tok, err := lexer.Next()
		if err != nil { return nil, fmt.Errorf("CMap token: %w", err) }
		if tok.Kind == syntax.TokenEOF { break }
		if tok.Kind == syntax.TokenKeyword {
			switch string(tok.Raw) {
			case "begincodespacerange", "beginbfchar", "beginbfrange", "begincidchar", "begincidrange":
				count, ok := tokenInteger(previous)
				if !ok || count < 0 || count > opts.MaxEntries-total { return nil, fmt.Errorf("invalid or excessive CMap block count before %s", tok.Raw) }
				total += count
				if err := c.parseBlock(lexer, string(tok.Raw), count, opts); err != nil { return nil, err }
			case "usecmap":
				if previous.Kind != syntax.TokenName { return nil, fmt.Errorf("usecmap must be preceded by a CMap name") }
				if c.baseName != "" { return nil, fmt.Errorf("multiple usecmap bases are unsupported") }
				c.baseName = string(previous.Bytes)
			}
		} else if tok.Kind == syntax.TokenName && bytes.Equal(tok.Bytes, []byte("WMode")) {
			value, err := lexer.Next()
			if err != nil {
				return nil, fmt.Errorf("CMap WMode value: %w", err)
			}
			mode, ok := tokenInteger(value)
			if !ok || mode > 1 {
				return nil, fmt.Errorf("CMap WMode must be 0 or 1")
			}
			operator, err := lexer.Next()
			if err != nil {
				return nil, fmt.Errorf("CMap WMode operator: %w", err)
			}
			if operator.Kind != syntax.TokenKeyword || string(operator.Raw) != "def" {
				return nil, fmt.Errorf("CMap WMode must be defined with def")
			}
			if c.writingModeSet {
				return nil, fmt.Errorf("duplicate CMap WMode")
			}
			c.writingMode = mode
			c.writingModeSet = true
			previous = operator
			continue
		} else if tok.Kind == syntax.TokenName && bytes.Equal(tok.Bytes, []byte("CMapName")) {
			value, err := lexer.Next()
			if err != nil { return nil, err }
			if value.Kind != syntax.TokenName { return nil, fmt.Errorf("CMapName must be a name") }
			c.name = string(value.Bytes)
			previous = value
			continue
		}
		previous = tok
	}
	if len(c.codeSpaces) == 0 { return nil, fmt.Errorf("CMap has no codespace ranges") }
	sort.Slice(c.uRanges, func(i,j int) bool { if len(c.uRanges[i].low)!=len(c.uRanges[j].low) { return len(c.uRanges[i].low)<len(c.uRanges[j].low) }; return c.uRanges[i].low<c.uRanges[j].low })
	sort.Slice(c.cidRanges, func(i,j int) bool { if len(c.cidRanges[i].low)!=len(c.cidRanges[j].low) { return len(c.cidRanges[i].low)<len(c.cidRanges[j].low) }; return c.cidRanges[i].low<c.cidRanges[j].low })
	if err := validateRanges(c.uRanges, c.cidRanges); err != nil { return nil, err }
	if err := validatePointRangeOverlaps(c.unicode, unicodeSourceIntervals(c.uRanges), "Unicode"); err != nil { return nil, err }
	if err := validatePointRangeOverlaps(c.cids, cidSourceIntervals(c.cidRanges), "CID"); err != nil { return nil, err }
	return c, nil
}

func tokenInteger(t syntax.Token) (int, bool) {
	if t.Kind != syntax.TokenNumber || t.Number < 0 || t.Number > 1<<30 || t.Number != float64(int(t.Number)) { return 0, false }
	return int(t.Number), true
}

func (c *CMap) parseBlock(lexer *syntax.Lexer, block string, count int, opts CMapOptions) error {
	next := func() (syntax.Token,error) { return lexer.Next() }
	for i:=0; i<count; i++ {
		switch block {
		case "begincodespacerange":
			lo,err:=next(); if err!=nil{return err}; hi,err:=next(); if err!=nil{return err}
			if lo.Kind!=syntax.TokenHexString || hi.Kind!=syntax.TokenHexString || len(lo.Bytes)==0 || len(lo.Bytes)!=len(hi.Bytes) || len(lo.Bytes)>opts.MaxCodeBytes || bytes.Compare(lo.Bytes,hi.Bytes)>0 { return fmt.Errorf("invalid CMap codespace range") }
			c.codeSpaces=append(c.codeSpaces,CMapCodeSpace{Low:append([]byte(nil),lo.Bytes...),High:append([]byte(nil),hi.Bytes...)})
		case "beginbfchar":
			src,err:=next(); if err!=nil{return err}; dst,err:=next(); if err!=nil{return err}
			if src.Kind!=syntax.TokenHexString || dst.Kind!=syntax.TokenHexString || len(src.Bytes)==0 || len(src.Bytes)>opts.MaxCodeBytes { return fmt.Errorf("invalid bfchar entry") }
			value,ok:=decodeUTF16BE(dst.Bytes); if !ok{return fmt.Errorf("invalid UTF-16BE bfchar destination")}
			if _,exists:=c.unicode[string(src.Bytes)];exists{return fmt.Errorf("duplicate bfchar source")}
			c.unicode[string(src.Bytes)]=value
		case "beginbfrange":
			lo,err:=next(); if err!=nil{return err}; hi,err:=next(); if err!=nil{return err}; dst,err:=next(); if err!=nil{return err}
			if lo.Kind!=syntax.TokenHexString || hi.Kind!=syntax.TokenHexString || len(lo.Bytes)==0 || len(lo.Bytes)!=len(hi.Bytes) || len(lo.Bytes)>opts.MaxCodeBytes || bytes.Compare(lo.Bytes,hi.Bytes)>0 { return fmt.Errorf("invalid bfrange source interval") }
			span:=codeOffset(string(hi.Bytes),string(lo.Bytes))+1
			r:=unicodeRange{low:string(lo.Bytes),high:string(hi.Bytes)}
			if dst.Kind==syntax.TokenHexString {
				if _,ok:=decodeUTF16BE(dst.Bytes);!ok{return fmt.Errorf("invalid UTF-16BE bfrange destination")}
				r.start=append([]byte(nil),dst.Bytes...)
				if _,ok:=incrementBytes(r.start,span-1);!ok{return fmt.Errorf("bfrange destination overflows")}
			} else if dst.Kind==syntax.TokenArrayStart {
				if span>uint64(opts.MaxArrayItems){return fmt.Errorf("bfrange array exceeds item limit")}
				r.array=make([]string,0,int(span))
				for j:=uint64(0);j<span;j++ { item,err:=next();if err!=nil{return err};if item.Kind!=syntax.TokenHexString{return fmt.Errorf("bfrange array item must be hex string")};value,ok:=decodeUTF16BE(item.Bytes);if !ok{return fmt.Errorf("invalid UTF-16BE bfrange array item")};r.array=append(r.array,value) }
				end,err:=next();if err!=nil{return err};if end.Kind!=syntax.TokenArrayEnd{return fmt.Errorf("unterminated bfrange destination array")}
			} else { return fmt.Errorf("invalid bfrange destination") }
			c.uRanges=append(c.uRanges,r)
		case "begincidchar":
			src,dst:=syntax.Token{},syntax.Token{};var err error
			src,err=next();if err!=nil{return err};dst,err=next();if err!=nil{return err}
			if src.Kind!=syntax.TokenHexString || len(src.Bytes)==0 || len(src.Bytes)>opts.MaxCodeBytes || dst.Kind!=syntax.TokenNumber || dst.Number<0 || dst.Number>4294967295 || dst.Number!=float64(uint32(dst.Number)){return fmt.Errorf("invalid cidchar entry")}
			if _,exists:=c.cids[string(src.Bytes)];exists{return fmt.Errorf("duplicate cidchar source")}
			c.cids[string(src.Bytes)]=uint32(dst.Number)
		case "begincidrange":
			lo,err:=next();if err!=nil{return err};hi,err:=next();if err!=nil{return err};dst,err:=next();if err!=nil{return err}
			if lo.Kind!=syntax.TokenHexString || hi.Kind!=syntax.TokenHexString || len(lo.Bytes)==0 || len(lo.Bytes)!=len(hi.Bytes) || len(lo.Bytes)>opts.MaxCodeBytes || bytes.Compare(lo.Bytes,hi.Bytes)>0 || dst.Kind!=syntax.TokenNumber || dst.Number<0 || dst.Number>4294967295 || dst.Number!=float64(uint32(dst.Number)){return fmt.Errorf("invalid cidrange entry")}
			span:=codeOffset(string(hi.Bytes),string(lo.Bytes))
			if span>uint64(^uint32(0)-uint32(dst.Number)){return fmt.Errorf("cidrange destination overflows")}
			c.cidRanges=append(c.cidRanges,cidRange{low:string(lo.Bytes),high:string(hi.Bytes),start:uint32(dst.Number)})
		}
	}
	end,err:=next();if err!=nil{return err}
	expected:=map[string]string{"begincodespacerange":"endcodespacerange","beginbfchar":"endbfchar","beginbfrange":"endbfrange","begincidchar":"endcidchar","begincidrange":"endcidrange"}[block]
	if end.Kind!=syntax.TokenKeyword || string(end.Raw)!=expected{return fmt.Errorf("expected %s after %s block",expected,block)}
	return nil
}

func validateRanges(unicodeRanges []unicodeRange, cidRanges []cidRange) error {
	for i:=1;i<len(unicodeRanges);i++ { a,b:=unicodeRanges[i-1],unicodeRanges[i];if len(a.low)==len(b.low)&&a.high>=b.low{return fmt.Errorf("overlapping bfrange source intervals")} }
	for i:=1;i<len(cidRanges);i++ { a,b:=cidRanges[i-1],cidRanges[i];if len(a.low)==len(b.low)&&a.high>=b.low{return fmt.Errorf("overlapping cidrange source intervals")} }
	return nil
}

// validatePointRangeOverlaps rejects a source code that is declared both as
// an individual mapping and as part of a range. Such ambiguity otherwise
// makes lookup depend on implementation precedence rather than the CMap data.
type cmapSourceInterval struct { low, high string }

func unicodeSourceIntervals(ranges []unicodeRange) []cmapSourceInterval {
	out := make([]cmapSourceInterval, len(ranges))
	for i, r := range ranges { out[i] = cmapSourceInterval{low: r.low, high: r.high} }
	return out
}

func cidSourceIntervals(ranges []cidRange) []cmapSourceInterval {
	out := make([]cmapSourceInterval, len(ranges))
	for i, r := range ranges { out[i] = cmapSourceInterval{low: r.low, high: r.high} }
	return out
}

func validatePointRangeOverlaps[V any](points map[string]V, ranges []cmapSourceInterval, label string) error {
	keys := make([]string, 0, len(points))
	for key := range points { keys = append(keys, key) }
	sort.Strings(keys)
	for _, key := range keys {
		i := sort.Search(len(ranges), func(i int) bool {
			return len(ranges[i].low) > len(key) ||
				(len(ranges[i].low) == len(key) && ranges[i].low > key)
		})
		for _, candidate := range []int{i-1, i} {
			if candidate < 0 || candidate >= len(ranges) { continue }
			r := ranges[candidate]
			if len(key) == len(r.low) && key >= r.low && key <= r.high {
				return fmt.Errorf("%s source %x overlaps a range mapping", label, []byte(key))
			}
		}
	}
	return nil
}

