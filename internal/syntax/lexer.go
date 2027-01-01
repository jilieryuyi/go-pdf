// Package syntax implements the byte-oriented PDF lexical and syntactic layer.
package syntax

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type TokenKind uint8

const (
	TokenEOF TokenKind = iota
	TokenNumber
	TokenName
	TokenLiteralString
	TokenHexString
	TokenArrayStart
	TokenArrayEnd
	TokenDictStart
	TokenDictEnd
	TokenKeyword
)

type Token struct {
	Kind   TokenKind
	Raw    []byte
	Bytes  []byte // decoded bytes for names and strings
	Number float64
	Offset int
	End    int
}

type LexerOptions struct {
	MaxTokenBytes int
}

type Lexer struct {
	data       []byte
	pos        int
	opts       LexerOptions
	allocation *parserAllocationLease
}

func NewLexer(data []byte, opts LexerOptions) *Lexer {
	if opts.MaxTokenBytes <= 0 {
		opts.MaxTokenBytes = 16 << 20
	}
	return &Lexer{data: data, opts: opts}
}

// newLexerWithAllocationLease is used by internal parser owners that retain
// the lease for as long as decoded token bytes can remain reachable.
func newLexerWithAllocationLease(data []byte, opts LexerOptions, lease *parserAllocationLease) *Lexer {
	l := NewLexer(data, opts)
	l.allocation = lease
	return l
}

func (l *Lexer) Offset() int { return l.pos }

func (l *Lexer) Next() (Token, error) {
	return l.NextContext(context.Background())
}

// NextContext returns the next token while periodically observing cancellation
// during whitespace, comment, and token scans.
func (l *Lexer) NextContext(ctx context.Context) (Token, error) {
	start := l.pos
	token, err := l.nextContext(ctx)
	if err != nil {
		// A failed token request must not consume a prefix of the token. In
		// particular, leaving the offset after a token-budget error would let a
		// retry tokenize the remaining suffix and bypass MaxTokenBytes.
		l.pos = start
		return Token{}, err
	}
	return token, nil
}

func (l *Lexer) nextContext(ctx context.Context) (Token, error) {
	if ctx == nil {
		return Token{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}
	if err := l.skipSpaceAndCommentsContext(ctx); err != nil {
		return Token{}, err
	}
	start := l.pos
	if start >= len(l.data) {
		return Token{Kind: TokenEOF, Offset: start, End: start}, nil
	}
	if err := l.checkTokenStart(start); err != nil {
		return Token{}, err
	}
	c := l.data[l.pos]
	switch c {
	case '[':
		l.pos++
		return l.token(TokenArrayStart, start, nil, 0), nil
	case ']':
		l.pos++
		return l.token(TokenArrayEnd, start, nil, 0), nil
	case '(':
		b, err := l.literalStringContext(ctx)
		if err != nil {
			return Token{}, err
		}
		if err := ctx.Err(); err != nil {
			return Token{}, err
		}
		return l.token(TokenLiteralString, start, b, 0), nil
	case '/':
		l.pos++
		for l.pos < len(l.data) && !isDelimiterOrSpace(l.data[l.pos]) {
			l.pos++
			if err := l.checkLength(start); err != nil {
				return Token{}, err
			}
			if err := checkLexerContext(ctx, l.pos); err != nil {
				return Token{}, err
			}
		}
		raw := l.data[start:l.pos]
		decoded, err := decodeNameWithLeaseContext(ctx, raw[1:], l.opts.MaxTokenBytes-1, l.allocation)
		if err != nil {
			return Token{}, fmt.Errorf("PDF name at byte %d: %w", start, err)
		}
		if err := ctx.Err(); err != nil {
			return Token{}, err
		}
		return l.token(TokenName, start, decoded, 0), nil
	case '<':
		if l.pos+1 < len(l.data) && l.data[l.pos+1] == '<' {
			l.pos += 2
			if err := l.checkLength(start); err != nil {
				return Token{}, err
			}
			return l.token(TokenDictStart, start, nil, 0), nil
		}
		b, err := l.hexStringContext(ctx)
		if err != nil {
			return Token{}, err
		}
		if err := ctx.Err(); err != nil {
			return Token{}, err
		}
		return l.token(TokenHexString, start, b, 0), nil
	case '>':
		if l.pos+1 < len(l.data) && l.data[l.pos+1] == '>' {
			l.pos += 2
			if err := l.checkLength(start); err != nil {
				return Token{}, err
			}
			return l.token(TokenDictEnd, start, nil, 0), nil
		}
		return Token{}, fmt.Errorf("unexpected '>' at byte %d", start)
	case ')', '{', '}':
		return Token{}, fmt.Errorf("unexpected delimiter %q at byte %d", c, start)
	default:
		for l.pos < len(l.data) && !isDelimiterOrSpace(l.data[l.pos]) {
			l.pos++
			if err := l.checkLength(start); err != nil {
				return Token{}, err
			}
			if err := checkLexerContext(ctx, l.pos); err != nil {
				return Token{}, err
			}
		}
		if l.pos == start {
			return Token{}, fmt.Errorf("cannot tokenize byte 0x%02x at %d", c, start)
		}
		raw := l.data[start:l.pos]
		isNumber, err := isPDFNumberContext(ctx, raw)
		if err != nil {
			return Token{}, err
		}
		if isNumber {
			// ParseFloat accepts a string, so check cancellation before its
			// byte-to-string conversion and again after the indivisible parse.
			if err := ctx.Err(); err != nil {
				return Token{}, err
			}
			n, parseErr := parseFloatWithAllocationLeaseContext(ctx, raw, l.allocation)
			if err := ctx.Err(); err != nil {
				return Token{}, err
			}
			if parseErr != nil {
				return Token{}, fmt.Errorf("invalid number at byte %d: %w", start, parseErr)
			}
			// ParseFloat can silently round a non-zero decimal to zero on
			// underflow. Do not let an out-of-range PDF value become a valid
			// zero, and keep non-finite values out of the object model.
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return Token{}, fmt.Errorf("number is outside float64 range at byte %d", start)
			}
			if n == 0 {
				nonZero, err := hasNonZeroDigitContext(ctx, raw)
				if err != nil {
					return Token{}, err
				}
				if nonZero {
					return Token{}, fmt.Errorf("number is outside float64 range at byte %d", start)
				}
			}
			if err := ctx.Err(); err != nil {
				return Token{}, err
			}
			return l.token(TokenNumber, start, nil, n), nil
		}
		if err := ctx.Err(); err != nil {
			return Token{}, err
		}
		return l.token(TokenKeyword, start, nil, 0), nil
	}
}

// parseFloatContext makes the byte-to-string copy interruptible. ParseFloat
// itself remains an indivisible standard-library operation, so cancellation
// is checked immediately before and after it.
func parseFloatContext(ctx context.Context, raw []byte) (float64, error) {
	return parseFloatWithAllocationLeaseContext(ctx, raw, nil)
}

// parseFloatWithAllocationLeaseContext accounts for the temporary string
// backing storage required by strconv.ParseFloat. The reservation is returned
// immediately after ParseFloat because the converted spelling does not escape.
func parseFloatWithAllocationLeaseContext(ctx context.Context, raw []byte, lease *parserAllocationLease) (float64, error) {
	if ctx == nil {
		return 0, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	units, err := parserAllocationUnitsForCapacity(len(raw), parserPAUByte)
	if err != nil {
		return 0, err
	}
	release, err := lease.acquireTemporary(ctx, units)
	if err != nil {
		return 0, err
	}
	defer release()

	var value strings.Builder
	value.Grow(len(raw))
	for offset := 0; offset < len(raw); {
		if offset > 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		end := offset + 16<<10
		if end > len(raw) {
			end = len(raw)
		}
		_, _ = value.Write(raw[offset:end])
		offset = end
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := strconv.ParseFloat(value.String(), 64)
	if contextErr := ctx.Err(); contextErr != nil {
		return 0, contextErr
	}
	return n, err
}

func (l *Lexer) token(k TokenKind, start int, b []byte, n float64) Token {
	return Token{Kind: k, Raw: l.data[start:l.pos], Bytes: b, Number: n, Offset: start, End: l.pos}
}

func (l *Lexer) skipSpaceAndComments() {
	_ = l.skipSpaceAndCommentsContext(context.Background())
}

func (l *Lexer) skipSpaceAndCommentsContext(ctx context.Context) error {
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		if isWhiteSpace(c) {
			l.pos++
			if err := checkLexerContext(ctx, l.pos); err != nil {
				return err
			}
			continue
		}
		if c == '%' {
			for l.pos < len(l.data) && l.data[l.pos] != '\r' && l.data[l.pos] != '\n' {
				l.pos++
				if err := checkLexerContext(ctx, l.pos); err != nil {
					return err
				}
			}
			continue
		}
		break
	}
	return ctx.Err()
}

func (l *Lexer) literalString() ([]byte, error) { return l.literalStringContext(context.Background()) }

func (l *Lexer) literalStringContext(ctx context.Context) ([]byte, error) {
	start := l.pos
	l.pos++
	maxDecodedBytes := l.opts.MaxTokenBytes - 2
	if maxDecodedBytes < 0 {
		maxDecodedBytes = 0
	}
	out, reservation, err := newLexerDecodedBuffer(ctx, l.allocation, maxDecodedBytes)
	if err != nil {
		return nil, err
	}
	_ = reservation // retained by the lease while decoded token bytes may be reachable
	depth := 1
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		l.pos++
		if err := checkLexerContext(ctx, l.pos); err != nil {
			return nil, err
		}
		switch c {
		case '(':
			depth++
			if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, c, maxDecodedBytes); err != nil {
				return nil, err
			}
		case ')':
			depth--
			if depth == 0 {
				// The closing delimiter is part of the source token too. Check
				// before returning so empty strings and boundary-sized strings
				// cannot bypass MaxTokenBytes.
				if l.pos-start > l.opts.MaxTokenBytes {
					return nil, fmt.Errorf("literal string exceeds token limit at byte %d", start)
				}
				return out, nil
			}
			if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, c, maxDecodedBytes); err != nil {
				return nil, err
			}
		case '\\':
			if l.pos >= len(l.data) {
				return nil, fmt.Errorf("unterminated escape in literal string at byte %d", start)
			}
			e := l.data[l.pos]
			l.pos++
			switch e {
			case 'n':
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\n', maxDecodedBytes); err != nil {
					return nil, err
				}
			case 'r':
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\r', maxDecodedBytes); err != nil {
					return nil, err
				}
			case 't':
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\t', maxDecodedBytes); err != nil {
					return nil, err
				}
			case 'b':
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\b', maxDecodedBytes); err != nil {
					return nil, err
				}
			case 'f':
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\f', maxDecodedBytes); err != nil {
					return nil, err
				}
			case '(', ')', '\\':
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, e, maxDecodedBytes); err != nil {
					return nil, err
				}
			case '\n': // line continuation: consume no bytes
			case '\r':
				if l.pos < len(l.data) && l.data[l.pos] == '\n' {
					l.pos++
				}
			default:
				if e >= '0' && e <= '7' {
					v := int(e - '0')
					for i := 0; i < 2 && l.pos < len(l.data) && l.data[l.pos] >= '0' && l.data[l.pos] <= '7'; i++ {
						v = v*8 + int(l.data[l.pos]-'0')
						l.pos++
					}
					if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, byte(v), maxDecodedBytes); err != nil {
						return nil, err
					}
				} else {
					if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, e, maxDecodedBytes); err != nil {
						return nil, err
					}
				}
			}
		default:
			if c == '\r' {
				if l.pos < len(l.data) && l.data[l.pos] == '\n' {
					l.pos++
				}
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\n', maxDecodedBytes); err != nil {
					return nil, err
				}
			} else if c == '\n' {
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, '\n', maxDecodedBytes); err != nil {
					return nil, err
				}
			} else {
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, c, maxDecodedBytes); err != nil {
					return nil, err
				}
			}
		}
		if l.pos-start > l.opts.MaxTokenBytes {
			return nil, fmt.Errorf("literal string exceeds token limit at byte %d", start)
		}
	}
	return nil, fmt.Errorf("unterminated literal string at byte %d", start)
}

func (l *Lexer) hexString() ([]byte, error) { return l.hexStringContext(context.Background()) }

func (l *Lexer) hexStringContext(ctx context.Context) ([]byte, error) {
	start := l.pos
	l.pos++
	maxDecodedBytes := 0
	if l.opts.MaxTokenBytes > 2 {
		maxDecodedBytes = (l.opts.MaxTokenBytes - 1) / 2
	}
	out, reservation, err := newLexerDecodedBuffer(ctx, l.allocation, maxDecodedBytes)
	if err != nil {
		return nil, err
	}
	_ = reservation // retained by the lease while decoded token bytes may be reachable
	var high byte
	hasHigh := false
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		l.pos++
		if err := checkLexerContext(ctx, l.pos); err != nil {
			return nil, err
		}
		// Count every source byte, including ignored whitespace. Otherwise an
		// attacker can make a hex token scan arbitrarily far without adding digits.
		if l.pos-start > l.opts.MaxTokenBytes {
			return nil, fmt.Errorf("hex string exceeds token limit at byte %d", start)
		}
		if c == '>' {
			if hasHigh {
				if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, high<<4, maxDecodedBytes); err != nil {
					return nil, err
				}
			}
			return out, nil
		}
		if isWhiteSpace(c) {
			continue
		}
		v, ok := hexValue(c)
		if !ok {
			return nil, fmt.Errorf("invalid hex string byte 0x%02x at %d", c, l.pos-1)
		}
		if !hasHigh {
			high = v
			hasHigh = true
		} else {
			if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, l.allocation, high<<4|v, maxDecodedBytes); err != nil {
				return nil, err
			}
			hasHigh = false
		}
	}
	return nil, fmt.Errorf("unterminated hex string at byte %d", start)
}

func decodeName(src []byte) ([]byte, error) {
	return decodeNameContext(context.Background(), src, len(src))
}

func decodeNameContext(ctx context.Context, src []byte, maxDecodedBytes int) ([]byte, error) {
	return decodeNameWithLeaseContext(ctx, src, maxDecodedBytes, nil)
}

func decodeNameWithLeaseContext(ctx context.Context, src []byte, maxDecodedBytes int, lease *parserAllocationLease) ([]byte, error) {
	if maxDecodedBytes < 0 {
		maxDecodedBytes = 0
	}
	out, reservation, err := newLexerDecodedBuffer(ctx, lease, maxDecodedBytes)
	if err != nil {
		return nil, err
	}
	_ = reservation // retained by the lease while decoded token bytes may be reachable
	for i := 0; i < len(src); i++ {
		if err := checkLexerContext(ctx, i); err != nil {
			return nil, err
		}
		if src[i] != '#' {
			if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, lease, src[i], maxDecodedBytes); err != nil {
				return nil, err
			}
			continue
		}
		if i+2 >= len(src) {
			return nil, fmt.Errorf("incomplete #xx escape")
		}
		a, ok1 := hexValue(src[i+1])
		b, ok2 := hexValue(src[i+2])
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("invalid #xx escape")
		}
		if err := appendLexerByteWithLeaseContext(ctx, &out, &reservation, lease, a<<4|b, maxDecodedBytes); err != nil {
			return nil, err
		}
		i += 2
	}
	return out, nil
}

// initialLexerDecodedCapacity keeps the eager allocation within the decoded
// payload bound implied by the source token budget.
func initialLexerDecodedCapacity(maxDecodedBytes int) int {
	if maxDecodedBytes <= 0 {
		return 0
	}
	if maxDecodedBytes < 32 {
		return maxDecodedBytes
	}
	return 32
}

// newLexerDecodedBuffer reserves the initial backing capacity before make.
// The reservation remains owned by the parse lease because returned Tokens can
// retain decoded bytes beyond the lexer call.
func newLexerDecodedBuffer(ctx context.Context, lease *parserAllocationLease, maxCapacity int) ([]byte, func(), error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("nil context")
	}
	capacity := initialLexerDecodedCapacity(maxCapacity)
	if capacity == 0 {
		return []byte{}, func() {}, nil
	}
	reservation, err := lease.acquireTemporary(ctx, parserAllocationUnits(capacity))
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		reservation()
		return nil, nil, err
	}
	return make([]byte, 0, capacity), reservation, nil
}

// appendLexerByteWithLeaseContext reserves replacement capacity before
// allocating it. The old capacity remains charged through copy and is released
// only after the new backing array has been installed.
func appendLexerByteWithLeaseContext(ctx context.Context, dst *[]byte, reservation *func(), lease *parserAllocationLease, value byte, maxCapacity int) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	if maxCapacity < 0 || len(*dst) >= maxCapacity {
		return fmt.Errorf("decoded token exceeds byte limit")
	}
	if len(*dst) == cap(*dst) {
		if err := ctx.Err(); err != nil {
			return err
		}
		nextCapacity := maxCapacity
		if cap(*dst) <= maxCapacity/2 {
			nextCapacity = cap(*dst) * 2
			if nextCapacity < 32 {
				nextCapacity = 32
			}
			if nextCapacity > maxCapacity {
				nextCapacity = maxCapacity
			}
		}
		if nextCapacity <= len(*dst) {
			return fmt.Errorf("decoded token buffer capacity overflow")
		}
		newReservation, err := lease.acquireTemporary(ctx, parserAllocationUnits(nextCapacity))
		if err != nil {
			return err
		}
		installed := false
		defer func() {
			if !installed {
				newReservation()
			}
		}()
		grown := make([]byte, len(*dst), nextCapacity)
		for offset := 0; offset < len(*dst); {
			if offset > 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			end := offset + 16<<10
			if end > len(*dst) {
				end = len(*dst)
			}
			copy(grown[offset:end], (*dst)[offset:end])
			offset = end
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		oldReservation := *reservation
		*dst = grown
		*reservation = newReservation
		installed = true
		if oldReservation != nil {
			oldReservation()
		}
	}
	*dst = append(*dst, value)
	return nil
}

// appendLexerByteContext grows decoded token buffers with cancellation checks
// around the potentially large copy performed when capacity is exhausted.
// maxCapacity is derived from the source-token budget and the token encoding.
func appendLexerByteContext(ctx context.Context, dst *[]byte, value byte, maxCapacity int) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	if maxCapacity < 0 || len(*dst) >= maxCapacity {
		return fmt.Errorf("decoded token exceeds byte limit")
	}
	if len(*dst) == cap(*dst) {
		if err := ctx.Err(); err != nil {
			return err
		}
		nextCapacity := maxCapacity
		if cap(*dst) <= maxCapacity/2 {
			nextCapacity = cap(*dst) * 2
			if nextCapacity < 32 {
				nextCapacity = 32
			}
			if nextCapacity > maxCapacity {
				nextCapacity = maxCapacity
			}
		}
		if nextCapacity <= len(*dst) {
			return fmt.Errorf("decoded token buffer capacity overflow")
		}
		grown := make([]byte, len(*dst), nextCapacity)
		for offset := 0; offset < len(*dst); {
			// The first chunk is covered by the pre-allocation check above.
			// Poll again between chunks so a large retained-buffer copy is
			// interruptible rather than one unbounded copy operation.
			if offset > 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			end := offset + 16<<10
			if end > len(*dst) {
				end = len(*dst)
			}
			copy(grown[offset:end], (*dst)[offset:end])
			offset = end
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		*dst = grown
	}
	*dst = append(*dst, value)
	return nil
}

func hasNonZeroDigitContext(ctx context.Context, b []byte) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	for i, c := range b {
		if i > 0 && i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		if c >= '1' && c <= '9' {
			return true, nil
		}
	}
	return false, ctx.Err()
}

func isPDFNumberContext(ctx context.Context, b []byte) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(b) == 0 {
		return false, nil
	}
	i := 0
	if b[i] == '+' || b[i] == '-' {
		i++
		if i == len(b) {
			return false, nil
		}
	}
	digits := 0
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		if i > 0 && i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		i++
		digits++
	}
	if i < len(b) && b[i] == '.' {
		i++
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			if i > 0 && i&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return false, err
				}
			}
			i++
			digits++
		}
	}
	return i == len(b) && digits > 0, ctx.Err()
}

func isWhiteSpace(c byte) bool {
	switch c {
	case 0, 9, 10, 12, 13, 32:
		return true
	}
	return false
}
func isDelimiterOrSpace(c byte) bool {
	if isWhiteSpace(c) {
		return true
	}
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}
func hexValue(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
func checkLexerContext(ctx context.Context, offset int) error {
	if offset&1023 == 0 {
		return ctx.Err()
	}
	return nil
}

func (l *Lexer) checkLength(start int) error {
	if l.pos-start > l.opts.MaxTokenBytes {
		return fmt.Errorf("token exceeds limit at byte %d", start)
	}
	return nil
}
func (l *Lexer) checkTokenStart(start int) error {
	if l.opts.MaxTokenBytes <= 0 {
		return nil
	}
	if start < 0 || start > len(l.data) {
		return fmt.Errorf("invalid lexer position")
	}
	return nil
}

// NextInlineImageID recognizes the ID operator directly from the source before
// ordinary tokenization can absorb an unseparated ASCII image payload into an
// oversized keyword token. It is only used while parsing an inline-image
// dictionary.
func (l *Lexer) NextInlineImageID(allowMissingSeparator bool) (Token, bool, error) {
	return l.NextInlineImageIDContext(context.Background(), allowMissingSeparator)
}

// NextInlineImageIDContext is the cancellation-aware form of NextInlineImageID.
// Cancellation restores the original offset so the lexer can be retried.
func (l *Lexer) NextInlineImageIDContext(ctx context.Context, allowMissingSeparator bool) (Token, bool, error) {
	startPos := l.pos
	if ctx == nil {
		return Token{}, false, fmt.Errorf("nil context")
	}
	if err := l.skipSpaceAndCommentsContext(ctx); err != nil {
		l.pos = startPos
		return Token{}, false, err
	}
	start := l.pos
	if start+2 > len(l.data) || l.data[start] != 'I' || l.data[start+1] != 'D' {
		return Token{}, false, nil
	}
	if !allowMissingSeparator && (start+2 >= len(l.data) || !isWhiteSpace(l.data[start+2])) {
		return Token{}, false, nil
	}
	l.pos += 2
	if err := l.checkLength(start); err != nil {
		l.pos = startPos
		return Token{}, false, err
	}
	if err := ctx.Err(); err != nil {
		l.pos = startPos
		return Token{}, false, err
	}
	return Token{Kind: TokenKeyword, Raw: l.data[start:l.pos], Offset: start, End: l.pos}, true, nil
}

// ReadInlineImageData consumes the single whitespace separator after an inline
// image ID operator, copies the image bytes, and advances past the EI marker.
// EI recognition follows the PDF whitespace/delimiter heuristic; because image
// data is arbitrary binary, a matching byte sequence inside the payload is
// inherently ambiguous without codec-specific knowledge of the image length.
func (l *Lexer) ReadInlineImageData(maxBytes int) ([]byte, error) {
	return l.ReadInlineImageDataContext(context.Background(), maxBytes)
}

// ReadInlineImageDataContext is the cancellation-aware form of
// ReadInlineImageData. Cancellation restores the original lexer offset.
func (l *Lexer) ReadInlineImageDataContext(ctx context.Context, maxBytes int) ([]byte, error) {
	startPos := l.pos
	data, err := l.readInlineImageDataContext(ctx, maxBytes, false)
	if err != nil {
		// A failed image-data read must not consume the separator or any
		// leading whitespace; callers may inspect the error and retry safely.
		l.pos = startPos
	}
	return data, err
}

// ReadInlineImageDataAfterID consumes image data after an ID token. It also
// supports ASCII-filter payload bytes that were lexed into the ID token.
func (l *Lexer) ReadInlineImageDataAfterID(token Token, maxBytes int, allowMissingSeparator bool) ([]byte, error) {
	return l.ReadInlineImageDataAfterIDContext(context.Background(), token, maxBytes, allowMissingSeparator)
}

// ReadInlineImageDataAfterIDContext is the cancellation-aware form of
// ReadInlineImageDataAfterID. Cancellation restores the original lexer offset.
func (l *Lexer) ReadInlineImageDataAfterIDContext(ctx context.Context, token Token, maxBytes int, allowMissingSeparator bool) ([]byte, error) {
	startPos := l.pos
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if token.Kind != TokenKeyword || len(token.Raw) < 2 || string(token.Raw[:2]) != "ID" {
		return nil, fmt.Errorf("invalid inline image ID token")
	}
	if token.Offset < 0 || token.Offset > len(l.data)-2 || !bytes.Equal(l.data[token.Offset:token.Offset+2], []byte("ID")) {
		return nil, fmt.Errorf("inline image ID token has an invalid source offset")
	}
	// The token must describe the bytes most recently consumed by this lexer.
	// Without this check, a stale token could make this method consume image
	// data after a later ID operator at the lexer's current position.
	if token.End < token.Offset || token.End > len(l.data) ||
		token.End-token.Offset != len(token.Raw) || l.pos != token.End {
		return nil, fmt.Errorf("inline image ID token does not match the current lexer position")
	}
	matches, err := equalBytesContext(ctx, l.data[token.Offset:token.End], token.Raw)
	if err != nil {
		return nil, err
	}
	if !matches {
		return nil, fmt.Errorf("inline image ID token does not match its source bytes")
	}
	if len(token.Raw) > 2 {
		if !allowMissingSeparator {
			return nil, fmt.Errorf("inline image ID must be followed by a whitespace separator at byte %d", token.Offset+2)
		}
		l.pos = token.Offset + 2
	}
	data, err := l.readInlineImageDataContext(ctx, maxBytes, allowMissingSeparator)
	// Rewinding an absorbed ID payload is internal, and any failed image-data
	// read must leave the caller at the post-ID token offset for a safe retry.
	if err != nil {
		l.pos = startPos
	}
	return data, err
}

// equalBytesContext compares potentially large token/source ranges in bounded
// chunks so validating a caller-supplied token remains cancellation-aware.
func equalBytesContext(ctx context.Context, a, b []byte) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(a) != len(b) {
		return false, nil
	}
	const chunkSize = 16 << 10
	for offset := 0; offset < len(a); {
		if offset > 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		end := offset + chunkSize
		if end > len(a) {
			end = len(a)
		}
		if !bytes.Equal(a[offset:end], b[offset:end]) {
			return false, nil
		}
		offset = end
	}
	return true, ctx.Err()
}

func (l *Lexer) readInlineImageData(maxBytes int, allowMissingSeparator bool) ([]byte, error) {
	return l.readInlineImageDataContext(context.Background(), maxBytes, allowMissingSeparator)
}

func (l *Lexer) readInlineImageDataContext(ctx context.Context, maxBytes int, allowMissingSeparator bool) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("inline image byte budget must be positive")
	}
	if maxBytes > int(^uint(0)>>1)-2 {
		return nil, fmt.Errorf("inline image byte budget exceeds platform scan limits")
	}
	scanBudget := maxBytes + 2 // Allow the maximum two-byte CRLF separator before EI.
	scanned := 0
	if allowMissingSeparator {
		// ASCIIHexDecode and ASCII85Decode permit omitted separators and
		// leading whitespace before their encoded payload. Count that skipped
		// input against the scan budget so whitespace cannot cause an
		// unbounded walk before the image-data scan begins.
		for l.pos < len(l.data) && isWhiteSpace(l.data[l.pos]) {
			if scanned == scanBudget {
				return nil, fmt.Errorf("inline image scan exceeds byte budget %d", maxBytes)
			}
			l.pos++
			scanned++
			if err := checkLexerContext(ctx, l.pos); err != nil {
				return nil, err
			}
		}
	} else if l.pos < len(l.data) && isWhiteSpace(l.data[l.pos]) {
		// The required separator after ID has already been consumed before
		// scanning the image payload. It is not part of the bounded search
		// window for payload bytes and the EI marker.
		if l.data[l.pos] == '\r' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '\n' {
			l.pos += 2
		} else {
			l.pos++
		}
	} else {
		return nil, fmt.Errorf("inline image ID must be followed by a whitespace separator at byte %d", l.pos)
	}
	start := l.pos
	for i := start; i+1 < len(l.data); i++ {
		if err := checkLexerContext(ctx, i); err != nil {
			return nil, err
		}
		if i-start > scanBudget-scanned {
			return nil, fmt.Errorf("inline image data exceeds byte budget %d", maxBytes)
		}
		if l.data[i] != 'E' || l.data[i+1] != 'I' {
			continue
		}
		if i+2 < len(l.data) && !isDelimiterOrSpace(l.data[i+2]) {
			continue
		}
		if i != start && !isWhiteSpace(l.data[i-1]) {
			continue
		}
		end := i
		if end > start {
			end--
			if l.data[end] == '\n' && end > start && l.data[end-1] == '\r' {
				end--
			}
		}
		if end-start > maxBytes {
			return nil, fmt.Errorf("inline image data exceeds byte budget %d", maxBytes)
		}
		// Check cancellation after locating and validating the terminator but
		// before allocating a buffer proportional to the payload size. The
		// periodic scan check may have happened up to 1 KiB earlier.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := copyBytesWithLeaseContext(ctx, l.data[start:end], l.allocation)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l.pos = i + 2
		return data, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(l.data)-start > scanBudget-scanned {
		return nil, fmt.Errorf("inline image data exceeds byte budget %d", maxBytes)
	}
	return nil, fmt.Errorf("inline image data has no valid EI terminator before end of content stream")
}

// EqualBytes compares a decoded token payload without converting arbitrary PDF
// bytes to UTF-8.
func (t Token) EqualBytes(v []byte) bool { return bytes.Equal(t.Bytes, v) }
