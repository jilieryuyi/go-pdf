package content

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

func TestParseContentOperations(t *testing.T) {
	operations, err := Parse([]byte("q 1 0 0 1 12 34 cm /F1 12 Tf (hello) Tj Q"), Options{})
	if err != nil { t.Fatal(err) }
	if len(operations) != 5 { t.Fatalf("got %d operations, want 5", len(operations)) }
	if operations[0].Name != "q" || len(operations[0].Operands) != 0 { t.Fatalf("first operation = %#v", operations[0]) }
	if operations[1].Name != "cm" || len(operations[1].Operands) != 6 { t.Fatalf("cm operation = %#v", operations[1]) }
	if operations[2].Name != "Tf" || len(operations[2].Operands) != 2 { t.Fatalf("Tf operation = %#v", operations[2]) }
	if operations[3].Name != "Tj" || len(operations[3].Operands) != 1 { t.Fatalf("Tj operation = %#v", operations[3]) }
	if value, ok := operations[3].Operands[0].(syntax.String); !ok || string(value) != "hello" { t.Fatalf("Tj operand = %#v", operations[3].Operands[0]) }
	if operations[4].Name != "Q" { t.Fatalf("last operation = %#v", operations[4]) }
}

func TestParseNestedContentOperands(t *testing.T) {
	operations, err := Parse([]byte("/Tag << /MCID 7 /ActualText (sample) /Flags [true false null] >> BDC EMC"), Options{})
	if err != nil { t.Fatal(err) }
	if len(operations) != 2 || operations[0].Name != "BDC" { t.Fatalf("operations = %#v", operations) }
	dict, ok := operations[0].Operands[1].(syntax.Dictionary)
	if !ok { t.Fatalf("BDC property operand = %T", operations[0].Operands[1]) }
	if _, ok := dict["Flags"].(syntax.Array); !ok { t.Fatalf("Flags = %T", dict["Flags"]) }
}

func TestParseRejectsDanglingOperandsAndMalformedInlineImages(t *testing.T) {
	if _, err := Parse([]byte("1 2 3"), Options{}); err == nil { t.Fatal("expected dangling operands error") }
	for _, input := range []string{
		"BI /W 1 /H 1 IDx",
		"BI /W 1 /H 1 ID",
		"BI /W ID",
		"BI /W 1 /W 2 ID x EI",
	} {
		if _, err := Parse([]byte(input), Options{}); err == nil {
			t.Errorf("expected malformed inline image rejection for %q", input)
		}
	}
}

func TestParseInlineImageIDSeparatorFilterExceptions(t *testing.T) {
	tests := []struct { name, input, wantData string; wantErr bool }{
		{name: "abbreviated ASCIIHex", input: "BI /F /AHx ID4142> EI", wantData: "4142>"},
		{name: "full ASCIIHex", input: "BI /Filter /ASCIIHexDecode ID4142> EI", wantData: "4142>"},
		{name: "abbreviated ASCII85 first decoding filter", input: "BI /F [/A85 /Fl] IDz~> EI", wantData: "z~>"},
		{name: "full ASCII85 first decoding filter", input: "BI /Filter [/ASCII85Decode /FlateDecode] IDz~> EI", wantData: "z~>"},
		{name: "abbreviated ASCIIHex first decoding filter", input: "BI /F [/AHx /Fl] ID4142> EI", wantData: "4142>"},
		{name: "ASCIIHex skips leading whitespace", input: "BI /F /AHx ID \r\n 4142> EI", wantData: "4142>"},
		{name: "abbreviated key takes precedence", input: "BI /F /Fl /Filter /AHx IDx EI", wantErr: true},
		{name: "ASCII85 only as later decoding filter requires separator", input: "BI /F [/Fl /A85] IDx EI", wantErr: true},
		{name: "ASCIIHex only as later decoding filter requires separator", input: "BI /F [/Fl /AHx] IDx EI", wantErr: true},
		{name: "ordinary filter requires separator", input: "BI /F /Fl IDx EI", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			operations, err := Parse([]byte(tc.input), Options{})
			if tc.wantErr { if err == nil { t.Fatalf("Parse(%q) succeeded, want error", tc.input) }; return }
			if err != nil { t.Fatalf("Parse(%q): %v", tc.input, err) }
			if len(operations) != 1 || operations[0].Name != "BI" { t.Fatalf("operations = %#v", operations) }
			if got := string(operations[0].InlineImageData); got != tc.wantData { t.Fatalf("inline image data = %q, want %q", got, tc.wantData) }
		})
	}
}

func TestParseInlineImageASCIIHexPayloadDoesNotUseTokenBudget(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 32)
	input := append([]byte("BI /F /AHx ID"), payload...)
	input = append(input, []byte(" EI")...)
	operations, err := Parse(input, Options{MaxTokenBytes: 8, MaxInlineImageBytes: 64})
	if err != nil { t.Fatalf("Parse large ASCIIHex payload: %v", err) }
	if len(operations) != 1 || !bytes.Equal(operations[0].InlineImageData, payload) {
		t.Fatalf("operations = %#v; expected one inline image with %d payload bytes", operations, len(payload))
	}
}

func TestParseInlineImageAcceptsAllLineEndingPairsAtExactBudget(t *testing.T) {
	lineEndings := []struct {
		name  string
		bytes string
	}{
		{name: "LF", bytes: "\n"},
		{name: "CR", bytes: "\r"},
		{name: "CRLF", bytes: "\r\n"},
	}
	for _, idSeparator := range lineEndings {
		for _, eiSeparator := range lineEndings {
			t.Run(idSeparator.name+"/"+eiSeparator.name, func(t *testing.T) {
				input := []byte("BI /W 2 ID" + idSeparator.bytes + "xy" + eiSeparator.bytes + "EI Q")
				operations, err := Parse(input, Options{MaxInlineImageBytes: 2})
				if err != nil {
					t.Fatalf("Parse() rejected exact-budget inline image: %v", err)
				}
				if len(operations) != 2 || operations[0].Name != "BI" || operations[1].Name != "Q" {
					t.Fatalf("operations = %#v, want BI followed by Q", operations)
				}
				if got := string(operations[0].InlineImageData); got != "xy" {
					t.Fatalf("inline image data = %q, want xy", got)
				}
			})
		}
	}
}

func TestParseInlineImagePreservesBinaryAndResumesOperators(t *testing.T) {
	input := append([]byte("q BI /W 2 /H 1 /BPC 8 /CS /RGB ID\r\n"), []byte{0x00, 0xff, 'E', 'I', 'x', 0x80}...)
	input = append(input, []byte("\r\nEI Q")...)
	operations, err := Parse(input, Options{})
	if err != nil { t.Fatal(err) }
	if len(operations) != 3 || operations[0].Name != "q" || operations[1].Name != "BI" || operations[2].Name != "Q" {
		t.Fatalf("operations = %#v", operations)
	}
	image := operations[1]
	if image.Offset != 2 { t.Fatalf("inline image offset = %d, want 2", image.Offset) }
	if got, want := image.InlineImageData, []byte{0x00, 0xff, 'E', 'I', 'x', 0x80}; !bytes.Equal(got, want) {
		t.Fatalf("inline image bytes = %v, want %v", got, want)
	}
	if len(image.InlineImageDictionary) != 4 {
		t.Fatalf("inline image dictionary = %#v", image.InlineImageDictionary)
	}
	if width, ok := image.InlineImageDictionary["W"].(syntax.Number); !ok || width != 2 {
		t.Fatalf("inline image width = %#v", image.InlineImageDictionary["W"])
	}
}

func TestParseInlineImageAllowsEmptyDataAndMultipleImages(t *testing.T) {
	operations, err := Parse([]byte("BI /W 0 ID\nEI BI /W 0 ID\nEI q"), Options{})
	if err != nil { t.Fatal(err) }
	if len(operations) != 3 || operations[0].Name != "BI" || operations[1].Name != "BI" || operations[2].Name != "q" {
		t.Fatalf("operations = %#v", operations)
	}
	if len(operations[0].InlineImageData) != 0 || len(operations[1].InlineImageData) != 0 {
		t.Fatal("empty inline image data should be preserved as empty")
	}
}

func TestParseInlineImageEnforcesDataBudget(t *testing.T) {
	if _, err := Parse([]byte("BI /W 4 ID\n1234\nEI"), Options{MaxInlineImageBytes: 3}); err == nil {
		t.Fatal("expected inline image byte budget error")
	}
	if _, err := Parse([]byte("BI /W 4 ID\n1234\nEI"), Options{MaxInlineImageBytes: 4}); err != nil {
		t.Fatalf("exact inline image byte budget should be accepted: %v", err)
	}
}

func TestParseInlineImageRejectsMissingSeparatorAndTerminator(t *testing.T) {
	if _, err := Parse([]byte("BI /W 1 IDx"), Options{}); err == nil {
		t.Fatal("expected ID separator or ID operator error")
	}
	if _, err := Parse([]byte("BI /W 1 ID\nabc"), Options{}); err == nil {
		t.Fatal("expected missing EI terminator error")
	}
}

func TestParseEnforcesOperationAndNestingBudgets(t *testing.T) {
	if _, err := Parse([]byte("q Q"), Options{MaxOperations: 1}); !errors.Is(err, ErrOperationLimit) { t.Fatalf("operation budget error = %v, want ErrOperationLimit", err) }
	if _, err := Parse([]byte("BI /W 0 ID\nEI Q"), Options{MaxOperations: 1}); err == nil {
		t.Fatal("expected inline image and following operator to share operation budget")
	}
	operations, err := Parse([]byte("q Q q"), Options{MaxOperations: 3})
	if err != nil {
		t.Fatalf("parse exactly three operations: %v", err)
	}
	if len(operations) != 3 || cap(operations) > 3 {
		t.Fatalf("operation slice len/cap = %d/%d, want len 3 and cap <= 3", len(operations), cap(operations))
	}
	if _, err := Parse([]byte("[[[1]]] Tj"), Options{MaxDepth: 1}); err == nil { t.Fatal("expected nesting budget error") }
}

func TestParseEnforcesTotalObjectBudget(t *testing.T) {
	if _, err := Parse([]byte("[1 2 3] Tj"), Options{MaxObjects: 3}); !errors.Is(err, ErrObjectLimit) {
		t.Fatalf("total content object budget error = %v, want ErrObjectLimit", err)
	}
}

func TestParseCountsDictionaryKeysAgainstTotalObjectBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
		maxObjects int
	}{
		{name: "nested dictionary", input: "<< /A 1 >> DP", maxObjects: 2},
		{name: "inline image dictionary", input: "BI /W 1 ID\nEI", maxObjects: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.input), Options{MaxObjects: tc.maxObjects}); err == nil {
				t.Fatalf("Parse(%q) succeeded with MaxObjects=%d; dictionary key must consume the object budget", tc.input, tc.maxObjects)
			}
		})
	}
}

func TestParseAcceptsDictionaryAtExactTotalObjectBudget(t *testing.T) {
	operations, err := Parse([]byte("<< /A 1 >> DP"), Options{MaxObjects: 3})
	if err != nil {
		t.Fatalf("Parse at exact dictionary object budget: %v", err)
	}
	if len(operations) != 1 || operations[0].Name != "DP" {
		t.Fatalf("operations = %#v", operations)
	}
	inline, err := Parse([]byte("BI /W 1 ID\nEI"), Options{MaxObjects: 3})
	if err != nil {
		t.Fatalf("inline image at exact object budget: %v", err)
	}
	if len(inline) != 1 || inline[0].Name != "BI" {
		t.Fatalf("inline image operations = %#v", inline)
	}
}

func TestParserTransfersOwnedDecodedTokenBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
		wantKind syntax.TokenKind
		want string
	}{
		{name: "name", input: "/A#20B", wantKind: syntax.TokenName, want: "A B"},
		{name: "literal string", input: "(hello\\nworld)", wantKind: syntax.TokenLiteralString, want: "hello\nworld"},
		{name: "hex string", input: "<414243>", wantKind: syntax.TokenHexString, want: "ABC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lexer := syntax.NewLexer([]byte(tc.input), syntax.LexerOptions{})
			token, err := lexer.Next()
			if err != nil {
				t.Fatal(err)
			}
			if token.Kind != tc.wantKind {
				t.Fatalf("token kind = %v, want %v", token.Kind, tc.wantKind)
			}
			parser := parser{lexer: lexer, opts: Options{MaxObjects: 10}}
			value, err := parser.value(token, 0)
			if err != nil {
				t.Fatal(err)
			}
			var got []byte
			switch v := value.(type) {
			case syntax.Name:
				got = []byte(v)
			case syntax.String:
				got = []byte(v)
			default:
				t.Fatalf("value type = %T", value)
			}
			if string(got) != tc.want {
				t.Fatalf("value = %q, want %q", got, tc.want)
			}
			if len(got) == 0 || &got[0] != &token.Bytes[0] {
				t.Fatal("content object should reuse the lexer-owned decoded byte buffer")
			}
		})
	}
}

func TestParseTransfersOperandSlicesWithoutAliasingOperations(t *testing.T) {
	operations, err := Parse([]byte("/First 1 op /Second 2 op q"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 3 {
		t.Fatalf("got %d operations, want 3", len(operations))
	}
	first, second := operations[0].Operands, operations[1].Operands
	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("operand lengths = %d and %d, want 2 each", len(first), len(second))
	}
	firstName, ok := first[0].(syntax.Name)
	if !ok || string(firstName) != "First" {
		t.Fatalf("first operation name operand = %#v", first[0])
	}
	secondName, ok := second[0].(syntax.Name)
	if !ok || string(secondName) != "Second" {
		t.Fatalf("second operation name operand = %#v", second[0])
	}
	if &first[0] == &second[0] {
		t.Fatal("completed operations must not share the mutable operand-slice backing array")
	}
	if operations[2].Operands != nil {
		t.Fatalf("operand-free operation operands = %#v, want nil", operations[2].Operands)
	}
}

func TestParseEnforcesOperandLimitBeforeConstructingNextOperand(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
	}{
		{name: "number", input: "1 2 Tj"},
		{name: "boolean", input: "true false Tj"},
		{name: "null", input: "null null Tj"},
		{name: "operand after nested array", input: "[1] 2 Tj"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.input), Options{MaxOperands: 1, MaxObjects: 100})
			if err == nil {
				t.Fatalf("Parse(%q) succeeded beyond MaxOperands=1", tc.input)
			}
			if !strings.Contains(err.Error(), "content operand limit") {
				t.Fatalf("error = %v, want content operand limit to be checked before object construction", err)
			}
		})
	}
}

func TestParseChecksNestedContainerLimitsBeforeChargingNextObject(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
		maxObjects int
		wantError string
	}{
		{name: "array element", input: "[1 2] Tj", maxObjects: 2, wantError: "content array element limit"},
		{name: "dictionary entry", input: "<< /A 1 /B 2 >> DP", maxObjects: 3, wantError: "content dictionary entry limit"},
		{name: "inline image dictionary entry", input: "BI /W 1 /H 1 ID\nEI", maxObjects: 3, wantError: "inline image dictionary entry limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.input), Options{MaxOperands: 1, MaxObjects: tc.maxObjects})
			if err == nil {
				t.Fatalf("Parse(%q) succeeded beyond MaxOperands=1", tc.input)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q before object-budget exhaustion", err, tc.wantError)
			}
		})
	}
}

func TestParseNestedArrayOperandLimitPrecedesNextObjectCharge(t *testing.T) {
	// The array itself and its first element consume two objects. The second
	// element must be rejected by the per-array MaxOperands bound before it
	// attempts to consume a third object.
	_, err := Parse([]byte("[1 2] Tj"), Options{MaxOperands: 1, MaxObjects: 2})
	if err == nil {
		t.Fatal("expected nested array element limit error")
	}
	if !strings.Contains(err.Error(), "content array element limit") {
		t.Fatalf("error = %v, want content array element limit before MaxObjects exhaustion", err)
	}
}

func TestParseEnforcesAbsoluteOperationBudgetWhenConfiguredHigher(t *testing.T) {
	data := bytes.Repeat([]byte("q "), maxOperationsBudget+1)
	_, err := Parse(data, Options{MaxOperations: maxOperationsBudget + 1})
	if err == nil {
		t.Fatal("Parse accepted more operations than the absolute resource budget")
	}
	if !strings.Contains(err.Error(), "content operation limit exceeds 1048576") {
		t.Fatalf("error = %v, want absolute operation budget error", err)
	}
}

func TestNormalizeOptionsClampsEveryParserResourceDimension(t *testing.T) {
	got := normalizeOptions(Options{
		MaxTokenBytes:       maxTokenBytesBudget + 1,
		MaxInlineImageBytes: maxInlineImageBytesBudget + 1,
		MaxDepth:            maxDepthBudget + 1,
		MaxOperands:         maxOperandsBudget + 1,
		MaxOperations:       maxOperationsBudget + 1,
		MaxObjects:          maxObjectsBudget + 1,
	})
	want := Options{
		MaxTokenBytes:       maxTokenBytesBudget,
		MaxInlineImageBytes: maxInlineImageBytesBudget,
		MaxDepth:            maxDepthBudget,
		MaxOperands:         maxOperandsBudget,
		MaxOperations:       maxOperationsBudget,
		MaxObjects:          maxObjectsBudget,
	}
	if got != want {
		t.Fatalf("normalizeOptions() = %#v, want %#v", got, want)
	}

	custom := normalizeOptions(Options{
		MaxTokenBytes:       1024,
		MaxInlineImageBytes: 2048,
		MaxDepth:            8,
		MaxOperands:         16,
		MaxOperations:       32,
		MaxObjects:          64,
	})
	if custom != (Options{MaxTokenBytes: 1024, MaxInlineImageBytes: 2048, MaxDepth: 8, MaxOperands: 16, MaxOperations: 32, MaxObjects: 64}) {
		t.Fatalf("normalizeOptions() changed smaller caller limits: %#v", custom)
	}
}

func TestParseClampsCallerConfiguredContentNestingDepth(t *testing.T) {
	depth := maxDepthBudget + 1
	input := strings.Repeat("[", depth) + strings.Repeat("]", depth) + " Tj"
	_, err := Parse([]byte(input), Options{MaxDepth: depth + 1})
	if err == nil {
		t.Fatal("Parse accepted nesting beyond the absolute depth budget")
	}
	if !strings.Contains(err.Error(), "content object nesting exceeds limit 256") {
		t.Fatalf("error = %v, want absolute content nesting limit", err)
	}
}


func TestParseEnforcesExactContainerNestingDepth(t *testing.T) {
	for _, tc := range []struct {
		name string
		input string
		maxDepth int
		wantErr bool
	}{
		{name: "one array at exact depth", input: "[1] Tj", maxDepth: 1},
		{name: "two arrays exceed depth", input: "[[1]] Tj", maxDepth: 1, wantErr: true},
		{name: "dictionary nested array exceeds depth", input: "<< /A [1] >> DP", maxDepth: 1, wantErr: true},
		{name: "inline image dictionary nested array exceeds depth", input: "BI /A [1] ID\nEI", maxDepth: 1, wantErr: true},
		{name: "inline image dictionary exact scalar depth", input: "BI /A 1 ID\nEI", maxDepth: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.input), Options{MaxDepth: tc.maxDepth})
			if tc.wantErr && err == nil {
				t.Fatalf("Parse(%q) succeeded beyond MaxDepth=%d", tc.input, tc.maxDepth)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Parse(%q) rejected exact MaxDepth=%d boundary: %v", tc.input, tc.maxDepth, err)
			}
		})
	}
}


func TestParseContextChecksCancellationBeforeReturningOperations(t *testing.T) {
	input := []byte("q")
	baseline := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 1 << 30}
	operations, err := ParseContext(baseline, input, Options{})
	if err != nil {
		t.Fatalf("baseline ParseContext() error = %v", err)
	}
	if len(operations) != 1 || operations[0].Name != "q" {
		t.Fatalf("baseline operations = %#v, want one q operation", operations)
	}
	if baseline.checks == 0 {
		t.Fatal("baseline performed no context checks")
	}

	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: baseline.checks}
	operations, err = ParseContext(ctx, input, Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() = (%#v, %v), want nil operations and context.Canceled", operations, err)
	}
	if operations != nil {
		t.Fatalf("canceled ParseContext() returned completed operations: %#v", operations)
	}
	if ctx.checks != baseline.checks {
		t.Fatalf("context checks = %d, want final publication check %d", ctx.checks, baseline.checks)
	}
}

func TestParseContextCancelsDuringInlineImageDataAndCanBeRetried(t *testing.T) {
	input := append([]byte("BI /F /AHx ID"), bytes.Repeat([]byte{'A'}, 1<<20)...)
	input = append(input, ' ', 'E', 'I')
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 18}
	if _, err := ParseContext(ctx, input, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() error = %v, want context.Canceled", err)
	}
	operations, err := ParseContext(context.Background(), input, Options{})
	if err != nil {
		t.Fatalf("ParseContext() retry failed: %v", err)
	}
	if len(operations) != 1 || len(operations[0].InlineImageData) != 1<<20 {
		t.Fatalf("retry operations=%d image bytes=%d", len(operations), len(operations[0].InlineImageData))
	}
}

func TestParseContextCancelsDuringNestedContentObjectAndCanBeRetried(t *testing.T) {
	input := []byte("[[1 2] 3] Tj")
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 12}
	if operations, err := ParseContext(ctx, input, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() = (%#v, %v), want nil operations and context.Canceled", operations, err)
	} else if operations != nil {
		t.Fatalf("canceled ParseContext() returned partial operations: %#v", operations)
	}
	if ctx.checks != ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation during nested operand parsing at check %d", ctx.checks, ctx.cancelAfter)
	}

	operations, err := ParseContext(context.Background(), input, Options{})
	if err != nil {
		t.Fatalf("ParseContext() retry failed: %v", err)
	}
	if len(operations) != 1 || operations[0].Name != "Tj" || len(operations[0].Operands) != 1 {
		t.Fatalf("retry operations = %#v, want one Tj operation with one nested array operand", operations)
	}
	outer, ok := operations[0].Operands[0].(syntax.Array)
	if !ok || len(outer) != 2 {
		t.Fatalf("retry outer array = %#v, want two elements", operations[0].Operands[0])
	}
	inner, ok := outer[0].(syntax.Array)
	if !ok || len(inner) != 2 {
		t.Fatalf("retry inner array = %#v, want two elements", outer[0])
	}
}

type parseCancelAfterChecksContext struct {
	context.Context
	checks int
	cancelAfter int
}

func (c *parseCancelAfterChecksContext) Err() error {
	c.checks++
	if c.checks >= c.cancelAfter {
		return context.Canceled
	}
	return nil
}



func TestParserChecksCancellationBeforeContainerAllocations(t *testing.T) {
	for _, tc := range []struct {
		name string
		token syntax.Token
	}{
		{name: "array", token: syntax.Token{Kind: syntax.TokenArrayStart}},
		{name: "dictionary", token: syntax.Token{Kind: syntax.TokenDictStart}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 1}
			p := parser{ctx: ctx, opts: normalizeOptions(Options{})}
			value, err := p.value(tc.token, 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("value() = (%#v, %v), want context.Canceled before container allocation", value, err)
			}
			if value != nil || ctx.checks != 1 {
				t.Fatalf("value() = %#v, context checks = %d; want nil and one check", value, ctx.checks)
			}
		})
	}

	t.Run("inline image dictionary", func(t *testing.T) {
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 1}
		p := parser{lexer: syntax.NewLexer(nil, syntax.LexerOptions{}), ctx: ctx, opts: normalizeOptions(Options{})}
		dictionary, data, err := p.inlineImage(0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("inlineImage() = (%#v, %v bytes, %v), want context.Canceled before dictionary allocation", dictionary, len(data), err)
		}
		if dictionary != nil || data != nil || ctx.checks != 1 {
			t.Fatalf("inlineImage() = (%#v, %v bytes), context checks = %d; want nil results and one check", dictionary, len(data), ctx.checks)
		}
	})
}


func TestParserChecksCancellationBeforeContainerGrowth(t *testing.T) {
	t.Run("array element", func(t *testing.T) {
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 5}
		p := parser{lexer: syntax.NewLexer([]byte("1]"), syntax.LexerOptions{}), ctx: ctx, opts: normalizeOptions(Options{})}
		value, err := p.value(syntax.Token{Kind: syntax.TokenArrayStart}, 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("value() = (%#v, %v), want cancellation before array growth", value, err)
		}
		if value != nil || ctx.checks != 5 {
			t.Fatalf("value() = %#v, context checks = %d; want nil and five checks", value, ctx.checks)
		}
	})

	t.Run("dictionary entry", func(t *testing.T) {
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 9}
		p := parser{lexer: syntax.NewLexer([]byte("/K 1 >>"), syntax.LexerOptions{}), ctx: ctx, opts: normalizeOptions(Options{})}
		value, err := p.value(syntax.Token{Kind: syntax.TokenDictStart}, 0)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("value() = (%#v, %v), want cancellation before dictionary growth", value, err)
		}
		if value != nil || ctx.checks != 9 {
			t.Fatalf("value() = %#v, context checks = %d; want nil and nine checks", value, ctx.checks)
		}
	})
}

func TestParseContextChecksCancellationBeforeOperandGrowth(t *testing.T) {
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 5}
	operations, err := ParseContext(ctx, []byte("1 Tj"), Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() = (%#v, %v), want cancellation before operand growth", operations, err)
	}
	if operations != nil || ctx.checks != 5 {
		t.Fatalf("ParseContext() = %#v, context checks = %d; want nil and five checks", operations, ctx.checks)
	}
}

func TestInlineImageChecksCancellationBeforeDictionaryGrowth(t *testing.T) {
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 10}
	p := parser{lexer: syntax.NewLexer([]byte("/W 1 IDx EI"), syntax.LexerOptions{}), ctx: ctx, opts: normalizeOptions(Options{})}
	dictionary, data, err := p.inlineImage(0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("inlineImage() = (%#v, %q, %v), want cancellation before dictionary growth", dictionary, data, err)
	}
	if dictionary != nil || data != nil || ctx.checks != 10 {
		t.Fatalf("inlineImage() = (%#v, %q), context checks = %d; want nil results and ten checks", dictionary, data, ctx.checks)
	}
}

func TestAppendContentOperationContextChecksCancellationBeforeGrowthAllocation(t *testing.T) {
	operations := make([]Operation, 1, 1)
	operations[0] = Operation{Name: "existing", Offset: 7}
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	var got []Operation
	var err error
	allocations := testing.AllocsPerRun(10, func() {
		ctx.checks = 0
		got, err = appendContentOperationContext(ctx, operations, Operation{Name: "next", Offset: 11}, 4)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendContentOperationContext() error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled growth returned operation slice: %#v", got)
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want 2 (before replacement allocation)", ctx.checks)
	}
	if allocations != 0 {
		t.Fatalf("canceled growth performed %v allocations, want 0", allocations)
	}
	if len(operations) != 1 || operations[0].Name != "existing" || operations[0].Offset != 7 {
		t.Fatalf("source operations changed after canceled growth: %#v", operations)
	}
}

func TestAppendContentOperationContextChecksCancellationAfterGrowthCopy(t *testing.T) {
	operations := make([]Operation, 1, 1)
	operations[0] = Operation{Name: "existing", Offset: 7}
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	got, err := appendContentOperationContext(ctx, operations, Operation{Name: "next", Offset: 11}, 4)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendContentOperationContext() error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled growth returned operation slice: %#v", got)
	}
	if ctx.checks != 3 {
		t.Fatalf("context checks = %d, want 3 (immediately after growth copy)", ctx.checks)
	}
	if len(operations) != 1 || operations[0].Name != "existing" || operations[0].Offset != 7 {
		t.Fatalf("source operations changed after canceled growth: %#v", operations)
	}
}

func TestParseContextCancelsDuringNestedContentDictionaryAndCanBeRetried(t *testing.T) {
	key := strings.Repeat("B", 2048)
	input := []byte("<< /A [1 2] /" + key + " 3 >> DP")
	// The first dictionary value is complete before scanning the long second
	// key. Cancel at the lexer checkpoint inside that key's name token.
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 13}
	if operations, err := ParseContext(ctx, input, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ParseContext() = (%#v, %v), want nil operations and context.Canceled", operations, err)
	} else if operations != nil {
		t.Fatalf("canceled ParseContext() returned partial operations: %#v", operations)
	}
	if ctx.checks != ctx.cancelAfter {
		t.Fatalf("context checks = %d, want cancellation during nested dictionary-key scanning at check %d", ctx.checks, ctx.cancelAfter)
	}

	operations, err := ParseContext(context.Background(), input, Options{})
	if err != nil {
		t.Fatalf("ParseContext() retry failed: %v", err)
	}
	if len(operations) != 1 || operations[0].Name != "DP" || len(operations[0].Operands) != 1 {
		t.Fatalf("retry operations = %#v, want one DP operation with one dictionary operand", operations)
	}
	dictionary, ok := operations[0].Operands[0].(syntax.Dictionary)
	if !ok || len(dictionary) != 2 {
		t.Fatalf("retry dictionary = %#v, want two entries", operations[0].Operands[0])
	}
	nested, ok := dictionary["A"].(syntax.Array)
	if !ok || len(nested) != 2 {
		t.Fatalf("retry nested array = %#v, want two elements", dictionary["A"])
	}
	if value, ok := dictionary[key].(syntax.Number); !ok || value != 3 {
		t.Fatalf("retry dictionary value for long key = %#v, want 3", dictionary[key])
	}
}


func TestAppendContentOperandContextChecksCancellationBeforeGrowthAllocation(t *testing.T) {
	operands := make([]syntax.Object, 1, 1)
	operands[0] = syntax.Boolean(false)
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	var got []syntax.Object
	var err error
	allocations := testing.AllocsPerRun(10, func() {
		ctx.checks = 0
		got, err = appendContentOperandContext(ctx, operands, syntax.Boolean(true), 8)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendContentOperandContext() error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled growth returned operand slice: %#v", got)
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want 2 (before replacement allocation)", ctx.checks)
	}
	if allocations != 0 {
		t.Fatalf("canceled growth performed %v allocations, want 0", allocations)
	}
	if len(operands) != 1 || operands[0] != syntax.Boolean(false) {
		t.Fatalf("source operands changed after canceled growth: %#v", operands)
	}
}

func TestAppendContentOperandContextChecksCancellationAfterGrowthCopy(t *testing.T) {
	operands := make([]syntax.Object, 1, 1)
	operands[0] = syntax.Boolean(false)
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	got, err := appendContentOperandContext(ctx, operands, syntax.Boolean(true), 8)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendContentOperandContext() error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled growth returned operand slice: %#v", got)
	}
	if ctx.checks != 3 {
		t.Fatalf("context checks = %d, want 3 (immediately after growth copy)", ctx.checks)
	}
	if len(operands) != 1 || operands[0] != syntax.Boolean(false) {
		t.Fatalf("source operands changed after canceled growth: %#v", operands)
	}
}

func TestAppendContentArrayContextChecksCancellationBeforeGrowthAllocation(t *testing.T) {
	values := make(syntax.Array, 1, 1)
	values[0] = syntax.Boolean(false)
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
	var got syntax.Array
	var err error
	allocations := testing.AllocsPerRun(10, func() {
		ctx.checks = 0
		got, err = appendContentArrayContext(ctx, values, syntax.Boolean(true), 8)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendContentArrayContext() error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled growth returned array: %#v", got)
	}
	if ctx.checks != 2 {
		t.Fatalf("context checks = %d, want 2 before replacement allocation", ctx.checks)
	}
	if allocations != 0 {
		t.Fatalf("canceled growth performed %v allocations, want 0", allocations)
	}
	if len(values) != 1 || values[0] != syntax.Boolean(false) {
		t.Fatalf("source array changed after canceled growth: %#v", values)
	}
}

func TestAppendContentArrayContextChecksCancellationAfterGrowthCopy(t *testing.T) {
	values := make(syntax.Array, 1, 1)
	values[0] = syntax.Boolean(false)
	ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 3}
	got, err := appendContentArrayContext(ctx, values, syntax.Boolean(true), 8)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("appendContentArrayContext() error = %v, want context.Canceled", err)
	}
	if got != nil {
		t.Fatalf("canceled growth returned array: %#v", got)
	}
	if ctx.checks != 3 {
		t.Fatalf("context checks = %d, want 3 immediately after growth copy", ctx.checks)
	}
	if len(values) != 1 || values[0] != syntax.Boolean(false) {
		t.Fatalf("source array changed after canceled growth: %#v", values)
	}
}

func TestSetContentDictionaryEntryContextChecksCancellation(t *testing.T) {
	t.Run("before insertion", func(t *testing.T) {
		values := make(syntax.Dictionary)
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 1}
		err := setContentDictionaryEntryContext(ctx, values, "K", syntax.Number(1))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("setContentDictionaryEntryContext() error = %v, want context.Canceled", err)
		}
		if _, exists := values["K"]; exists {
			t.Fatalf("dictionary was modified after pre-insertion cancellation: %#v", values)
		}
	})
	t.Run("after insertion", func(t *testing.T) {
		values := make(syntax.Dictionary)
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
		err := setContentDictionaryEntryContext(ctx, values, "K", syntax.Number(1))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("setContentDictionaryEntryContext() error = %v, want context.Canceled", err)
		}
		if got, exists := values["K"]; !exists || got != syntax.Number(1) {
			t.Fatalf("dictionary entry = (%#v, %t), want inserted value before post-insertion cancellation", got, exists)
		}
	})
}

func TestContentDictionaryKeyContextChecksCancellation(t *testing.T) {
	t.Run("before key copy", func(t *testing.T) {
		key := bytes.Repeat([]byte("K"), 4096)
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 1}
		var got string
		var err error
		allocations := testing.AllocsPerRun(10, func() {
			ctx.checks = 0
			got, err = contentDictionaryKeyContext(ctx, key)
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("contentDictionaryKeyContext() error = %v, want context.Canceled", err)
		}
		if got != "" {
			t.Fatalf("canceled key conversion returned %d bytes", len(got))
		}
		if ctx.checks != 1 {
			t.Fatalf("context checks = %d, want 1 before key copy", ctx.checks)
		}
		if allocations != 0 {
			t.Fatalf("canceled key conversion performed %v allocations, want 0", allocations)
		}
	})
	t.Run("after key copy", func(t *testing.T) {
		key := []byte("LongDictionaryKey")
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
		got, err := contentDictionaryKeyContext(ctx, key)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("contentDictionaryKeyContext() error = %v, want context.Canceled", err)
		}
		if got != "" {
			t.Fatalf("canceled key conversion returned %q", got)
		}
		if ctx.checks != 2 {
			t.Fatalf("context checks = %d, want 2 after key copy", ctx.checks)
		}
	})
}



func TestContentTokenStringContextChecksCancellation(t *testing.T) {
	t.Run("before operator name copy", func(t *testing.T) {
		raw := bytes.Repeat([]byte("q"), 4096)
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 1}
		var got string
		var err error
		allocations := testing.AllocsPerRun(10, func() {
			ctx.checks = 0
			got, err = contentTokenStringContext(ctx, raw)
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("contentTokenStringContext() error = %v, want context.Canceled", err)
		}
		if got != "" {
			t.Fatalf("canceled operator-name conversion returned %d bytes", len(got))
		}
		if ctx.checks != 1 {
			t.Fatalf("context checks = %d, want 1 before operator-name copy", ctx.checks)
		}
		if allocations != 0 {
			t.Fatalf("canceled operator-name conversion performed %v allocations, want 0", allocations)
		}
	})
	t.Run("after operator name copy", func(t *testing.T) {
		raw := []byte("LongContentOperatorName")
		ctx := &parseCancelAfterChecksContext{Context: context.Background(), cancelAfter: 2}
		got, err := contentTokenStringContext(ctx, raw)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("contentTokenStringContext() error = %v, want context.Canceled", err)
		}
		if got != "" {
			t.Fatalf("canceled operator-name conversion returned %q", got)
		}
		if ctx.checks != 2 {
			t.Fatalf("context checks = %d, want 2 after operator-name copy", ctx.checks)
		}
	})
}
