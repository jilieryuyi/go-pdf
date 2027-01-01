package syntax

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
)

// ErrResourceLimit identifies parser budget exhaustion independently of malformed syntax.
var ErrResourceLimit = errors.New("PDF parser resource limit exceeded")

// detachTokenRaw gives a retained token independent ownership of its
// original spelling. Token.Raw otherwise aliases the complete parser input.
func detachTokenRaw(token Token) Token {
	if token.Raw != nil {
		token.Raw = append([]byte(nil), token.Raw...)
	}
	if token.Bytes != nil {
		token.Bytes = append([]byte(nil), token.Bytes...)
	}
	return token
}

// detachTokenMapRaw detaches the original spellings in a token map.
func detachTokenMapRaw(tokens map[string]Token) {
	for key, token := range tokens {
		tokens[key] = detachTokenRaw(token)
	}
}

// detachTokenSliceMapRaw detaches original spellings in token slices.
func detachTokenSliceMapRaw(tokens map[string][]Token) {
	for key, values := range tokens {
		for i := range values {
			values[i] = detachTokenRaw(values[i])
		}
		tokens[key] = values
	}
}

// detachTokenRawContext gives a retained token independent ownership of its
// original and decoded bytes while observing cancellation during the copies.
func detachTokenRawContext(ctx context.Context, token Token) (Token, error) {
	return detachTokenRawWithLeaseContext(ctx, token, nil)
}

// detachTokenRawWithLeaseContext charges both retained token byte slices
// before copying them away from the parser input window.
func detachTokenRawWithLeaseContext(ctx context.Context, token Token, lease *parserAllocationLease) (Token, error) {
	if ctx == nil {
		return Token{}, fmt.Errorf("nil context")
	}
	var err error
	if token.Raw != nil {
		token.Raw, err = copyBytesWithLeaseContext(ctx, token.Raw, lease)
		if err != nil {
			return Token{}, err
		}
	}
	if token.Bytes != nil {
		token.Bytes, err = copyBytesWithLeaseContext(ctx, token.Bytes, lease)
		if err != nil {
			return Token{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}
	return token, nil
}

// detachTokenMapRawContext detaches retained token spellings with cancellation.
func detachTokenMapRawContext(ctx context.Context, tokens map[string]Token) error {
	return detachTokenMapRawWithLeaseContext(ctx, tokens, nil)
}

func detachTokenMapRawWithLeaseContext(ctx context.Context, tokens map[string]Token, lease *parserAllocationLease) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	for key, token := range tokens {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := detachTokenRawWithLeaseContext(ctx, token, lease)
		if err != nil {
			return err
		}
		tokens[key] = token
	}
	return ctx.Err()
}

// detachTokenSliceMapRawContext detaches token slices with cancellation.
func detachTokenSliceMapRawContext(ctx context.Context, tokens map[string][]Token) error {
	return detachTokenSliceMapRawWithLeaseContext(ctx, tokens, nil)
}

func detachTokenSliceMapRawWithLeaseContext(ctx context.Context, tokens map[string][]Token, lease *parserAllocationLease) error {
	return detachTokenSliceMapRawWithReservationsContext(ctx, tokens, lease, nil)
}

// detachTokenSliceMapRawWithReservationsContext replaces parser-captured token
// slices with exact-length retained storage. The optional reservation map owns
// the old parser-capacity handles; each is released only after its replacement
// has been installed, preserving overlap accounting without retaining scratch
// capacity for the lifetime of the returned object.
func detachTokenSliceMapRawWithReservationsContext(ctx context.Context, tokens map[string][]Token, lease *parserAllocationLease, oldReservations map[string]func()) error {
	if ctx == nil {
		return fmt.Errorf("nil context")
	}
	for key, values := range tokens {
		if err := ctx.Err(); err != nil {
			return err
		}
		if values == nil {
			continue
		}
		// Admit the exact replacement slots before allocation. Keep the old
		// capacity reservation until the detached slice has been installed.
		units, err := parserAllocationUnitsForCapacity(len(values), parserPAUTokenSlot)
		if err != nil {
			return err
		}
		if _, err := lease.acquireTemporary(ctx, units); err != nil {
			return err
		}
		detached := make([]Token, len(values))
		for i := range values {
			token, err := detachTokenRawWithLeaseContext(ctx, values[i], lease)
			if err != nil {
				return err
			}
			detached[i] = token
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		tokens[key] = detached
		if oldReservations != nil {
			if release := oldReservations[key]; release != nil {
				release()
				delete(oldReservations, key)
			}
		}
	}
	return ctx.Err()
}

type ParserOptions struct {
	Lexer            LexerOptions
	MaxDepth         int
	MaxArrayElements int
	MaxDictEntries   int
	MaxObjects       int
	MaxStreamBytes   int
}

type Parser struct {
	ctx                               context.Context
	lexer                             *Lexer
	opts                              ParserOptions
	buf                               []Token
	allocation                        *parserAllocationLease
	bufReservation                    func()
	bufReservedCapacity               int
	dictionaryPathReservation         func()
	dictionaryPathCapacity            int
	objects                           int
	topLevelIntegerTokens             map[string]Token
	topLevelArrayTokens               map[string][]Token
	topLevelArrayReservations         map[string]func()
	topLevelArrayReservationsReserved bool
	topLevelArrayKey                  string
	nestedIntegerTokens               map[string]Token
	topLevelIntegerMapReserved        bool
	topLevelArrayMapReserved          bool
	nestedIntegerMapReserved          bool
	dictionaryPath                    []string
}

func NewParser(data []byte, opts ParserOptions) *Parser {
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 128
	}
	if opts.MaxArrayElements <= 0 {
		opts.MaxArrayElements = 1 << 20
	}
	if opts.MaxDictEntries <= 0 {
		opts.MaxDictEntries = 1 << 20
	}
	if opts.MaxObjects <= 0 {
		opts.MaxObjects = 2_000_000
	}
	if opts.MaxStreamBytes <= 0 {
		opts.MaxStreamBytes = 512 << 20
	}
	return &Parser{ctx: context.Background(), lexer: NewLexer(data, opts.Lexer), opts: opts}
}

// newParserWithAllocationLease is the internal entry point for callers that
// own a transient PAU lease. Public constructors retain their existing API.
func newParserWithAllocationLease(data []byte, opts ParserOptions, lease *parserAllocationLease) *Parser {
	p := NewParser(data, opts)
	p.allocation = lease
	p.lexer = newLexerWithAllocationLease(data, opts.Lexer, lease)
	return p
}

const maxParserLookaheadTokens = 2

// releaseLookaheadReservation ends the lifetime of Parser.buf. Lookahead
// tokens never escape a completed parse, unlike the returned Object graph.
func (p *Parser) releaseLookaheadReservation() {
	if p == nil {
		return
	}
	if p.bufReservation != nil {
		p.bufReservation()
		p.bufReservation = nil
	}
	p.buf = nil
	p.bufReservedCapacity = 0
}

// ParseObject parses exactly one PDF object and rejects trailing non-comment data.
func ParseObject(data []byte, opts ParserOptions) (Object, error) {
	return ParseObjectContext(context.Background(), data, opts)
}

// ParseObjectContext parses exactly one PDF object and observes cancellation
// while lexing and traversing nested arrays and dictionaries.
func ParseObjectContext(ctx context.Context, data []byte, opts ParserOptions) (Object, error) {
	return parseObjectContextWithAllocationLease(ctx, data, opts, nil)
}

// parseObjectContextWithAllocationLease keeps decoded token buffers under the
// caller's lease until that owner has detached any token-backed result data.
func parseObjectContextWithAllocationLease(ctx context.Context, data []byte, opts ParserOptions, lease *parserAllocationLease) (Object, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := newParserWithAllocationLease(data, opts, lease)
	p.ctx = ctx
	defer p.releaseLookaheadReservation()
	defer p.releaseDictionaryPathReservation()
	obj, err := p.parse(0)
	if err != nil {
		return nil, err
	}
	tok, err := p.next()
	if err != nil {
		return nil, err
	}
	if tok.Kind != TokenEOF {
		return nil, fmt.Errorf("unexpected trailing token at byte %d", tok.Offset)
	}
	// The final EOF token completes parsing, but cancellation may have become
	// observable since the lexer produced it. Do not expose a completed object
	// until the caller's context has been checked once more.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return obj, nil
}

func (p *Parser) parse(depth int) (Object, error) {
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	p.objects++
	if p.objects > p.opts.MaxObjects {
		return nil, fmt.Errorf("%w: PDF object count exceeds limit %d", ErrResourceLimit, p.opts.MaxObjects)
	}
	if depth > p.opts.MaxDepth {
		return nil, fmt.Errorf("%w: PDF object nesting exceeds limit %d", ErrResourceLimit, p.opts.MaxDepth)
	}
	if err := p.allocation.acquire(p.ctx, parserPAUObjectNode); err != nil {
		return nil, err
	}
	tok, err := p.next()
	if err != nil {
		return nil, err
	}
	switch tok.Kind {
	case TokenNumber:
		isInteger, err := isIntegerTokenContext(p.ctx, tok)
		if err != nil {
			return nil, err
		}
		if isInteger {
			second, e := p.peek(0)
			if e != nil {
				return nil, e
			}
			third, e := p.peek(1)
			if e != nil {
				return nil, e
			}
			secondIsInteger := false
			if second.Kind == TokenNumber {
				secondIsInteger, e = isIntegerTokenContext(p.ctx, second)
				if e != nil {
					return nil, e
				}
			}
			if secondIsInteger && third.Kind == TokenKeyword && rawKeywordEquals(third.Raw, "R") {
				if tok.Number <= 0 || tok.Number > math.MaxUint32 || second.Number < 0 || second.Number > math.MaxUint16 {
					return nil, fmt.Errorf("indirect reference out of range at byte %d", tok.Offset)
				}
				_, _ = p.next()
				_, _ = p.next()
				return Reference{ObjectNumber: uint32(tok.Number), Generation: uint16(second.Number)}, nil
			}
		}
		return Number(tok.Number), nil
	case TokenName:
		decoded, err := copyBytesWithLeaseContext(p.ctx, tok.Bytes, p.allocation)
		if err != nil {
			return nil, err
		}
		return Name(decoded), nil
	case TokenLiteralString, TokenHexString:
		decoded, err := copyBytesWithLeaseContext(p.ctx, tok.Bytes, p.allocation)
		if err != nil {
			return nil, err
		}
		return String(decoded), nil
	case TokenArrayStart:
		var out Array
		arrayCapacity := 0
		var arrayReservation func()
		captureKey := ""
		if depth == 1 && p.topLevelArrayKey != "" {
			captureKey = p.topLevelArrayKey
		}
		var directTokens []Token
		directTokenCapacity := 0
		var directTokenReservation func()
		for {
			next, e := p.peek(0)
			if e != nil {
				return nil, e
			}
			if next.Kind == TokenArrayEnd {
				_, _ = p.next()
				if captureKey != "" {
					if err := p.reserveParserMetadataMapEntry(&p.topLevelArrayMapReserved); err != nil {
						return nil, err
					}
					if p.topLevelArrayTokens == nil {
						p.topLevelArrayTokens = make(map[string][]Token)
					}
					p.topLevelArrayTokens[captureKey] = directTokens
					if p.topLevelArrayReservations != nil {
						if oldReservation := p.topLevelArrayReservations[captureKey]; oldReservation != nil {
							oldReservation()
							delete(p.topLevelArrayReservations, captureKey)
						}
					}
					if directTokenReservation != nil {
						if err := p.reserveParserMetadataMapEntry(&p.topLevelArrayReservationsReserved); err != nil {
							return nil, err
						}
						if p.topLevelArrayReservations == nil {
							p.topLevelArrayReservations = make(map[string]func())
						}
						p.topLevelArrayReservations[captureKey] = directTokenReservation
						directTokenReservation = nil
					}
				}
				return out, nil
			}
			if next.Kind == TokenEOF {
				return nil, fmt.Errorf("unterminated array at byte %d", tok.Offset)
			}
			if len(out) >= p.opts.MaxArrayElements {
				return nil, fmt.Errorf("%w: array element limit exceeded at byte %d", ErrResourceLimit, tok.Offset)
			}
			if captureKey != "" {
				var appendErr error
				directTokens, directTokenCapacity, appendErr = p.appendParserDirectToken(
					directTokens, directTokenCapacity, &directTokenReservation, next,
				)
				if appendErr != nil {
					return nil, appendErr
				}
			}
			v, e := p.parse(depth + 1)
			if e != nil {
				return nil, e
			}
			out, arrayCapacity, e = p.appendParserArrayValue(out, arrayCapacity, &arrayReservation, v)
			if e != nil {
				return nil, e
			}
		}
	case TokenDictStart:
		if err := p.allocation.acquire(p.ctx, parserPAUMapHeader); err != nil {
			return nil, err
		}
		out := make(Dictionary)
		for {
			key, e := p.peek(0)
			if e != nil {
				return nil, e
			}
			if key.Kind == TokenDictEnd {
				_, _ = p.next()
				return out, nil
			}
			if key.Kind == TokenEOF {
				return nil, fmt.Errorf("unterminated dictionary at byte %d", tok.Offset)
			}
			if key.Kind != TokenName {
				return nil, fmt.Errorf("dictionary key must be a Name at byte %d", key.Offset)
			}
			if len(out) >= p.opts.MaxDictEntries {
				return nil, fmt.Errorf("%w: dictionary entry limit exceeded at byte %d", ErrResourceLimit, tok.Offset)
			}
			_, _ = p.next()
			name, err := copyStringWithLeaseContext(p.ctx, key.Bytes, p.allocation)
			if err != nil {
				return nil, err
			}
			if _, exists := out[name]; exists {
				if len(name) > maxParserErrorPreviewBytes {
					return nil, fmt.Errorf("duplicate dictionary key %q... at byte %d", name[:maxParserErrorPreviewBytes], key.Offset)
				}
				return nil, fmt.Errorf("duplicate dictionary key %q at byte %d", name, key.Offset)
			}
			if err := p.allocation.acquire(p.ctx, parserPAUMapEntry); err != nil {
				return nil, err
			}
			valueToken, e := p.peek(0)
			if e != nil {
				return nil, e
			}
			if depth == 0 && valueToken.Kind == TokenArrayStart {
				p.topLevelArrayKey = name
			}
			if e = p.appendDictionaryPath(name); e != nil {
				return nil, e
			}
			value, e := p.parse(depth + 1)
			p.dictionaryPath = p.dictionaryPath[:len(p.dictionaryPath)-1]
			if depth == 0 {
				p.topLevelArrayKey = ""
			}
			if e != nil {
				return nil, e
			}
			valueIsInteger := false
			if depth == 0 {
				valueIsInteger, e = isIntegerTokenContext(p.ctx, valueToken)
				if e != nil {
					return nil, e
				}
			}
			if valueIsInteger {
				if e = p.reserveParserMetadataMapEntry(&p.topLevelIntegerMapReserved); e != nil {
					return nil, e
				}
				if p.topLevelIntegerTokens == nil {
					p.topLevelIntegerTokens = make(map[string]Token)
				}
				p.topLevelIntegerTokens[name] = valueToken
			}
			if depth >= 1 && len(p.dictionaryPath) == 1 && valueToken.Kind == TokenNumber {
				if e = p.reserveParserMetadataMapEntry(&p.nestedIntegerMapReserved); e != nil {
					return nil, e
				}
				if p.nestedIntegerTokens == nil {
					p.nestedIntegerTokens = make(map[string]Token)
				}
				nestedKey, keyErr := concatParserDictionaryKeyWithLeaseContext(p.ctx, p.dictionaryPath[0], name, p.allocation)
				if keyErr != nil {
					return nil, keyErr
				}
				p.nestedIntegerTokens[nestedKey] = valueToken
			}
			out[name] = value
		}
	case TokenKeyword:
		switch {
		case rawKeywordEquals(tok.Raw, "null"):
			return Null{}, nil
		case rawKeywordEquals(tok.Raw, "true"):
			return Boolean(true), nil
		case rawKeywordEquals(tok.Raw, "false"):
			return Boolean(false), nil
		default:
			if len(tok.Raw) > maxParserErrorPreviewBytes {
				return nil, fmt.Errorf("unexpected keyword %q... at byte %d", tok.Raw[:maxParserErrorPreviewBytes], tok.Offset)
			}
			return nil, fmt.Errorf("unexpected keyword %q at byte %d", tok.Raw, tok.Offset)
		}
	case TokenArrayEnd, TokenDictEnd:
		return nil, fmt.Errorf("unexpected closing delimiter at byte %d", tok.Offset)
	case TokenEOF:
		return nil, fmt.Errorf("expected PDF object at byte %d", tok.Offset)
	default:
		return nil, fmt.Errorf("unsupported token at byte %d", tok.Offset)
	}
}

const maxParserErrorPreviewBytes = 32

// rawKeywordEquals compares an untrusted token spelling without allocating a
// temporary string proportional to the token's length.
func rawKeywordEquals(raw []byte, keyword string) bool {
	if len(raw) != len(keyword) {
		return false
	}
	for i := range raw {
		if raw[i] != keyword[i] {
			return false
		}
	}
	return true
}

// concatParserDictionaryKeyWithLeaseContext builds a retained nested-token
// metadata key only after reserving its complete byte length.
func concatParserDictionaryKeyWithLeaseContext(ctx context.Context, prefix, name string, lease *parserAllocationLease) (string, error) {
	maxInt := int(^uint(0) >> 1)
	if len(name) >= maxInt || len(prefix) > maxInt-len(name)-1 {
		return "", ErrResourceLimit
	}
	total := len(prefix) + 1 + len(name)
	if err := lease.acquire(ctx, parserAllocationUnits(total)); err != nil {
		return "", err
	}
	var builder strings.Builder
	builder.Grow(total)
	write := func(value string) error {
		const chunkSize = 16 << 10
		for offset := 0; offset < len(value); {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := offset + chunkSize
			if end > len(value) {
				end = len(value)
			}
			_, _ = builder.WriteString(value[offset:end])
			offset = end
		}
		return nil
	}
	if err := write(prefix); err != nil {
		return "", err
	}
	if _, err := builder.WriteString("."); err != nil {
		return "", err
	}
	if err := write(name); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return builder.String(), nil
}

// copyBytesWithLeaseContext reserves retained object bytes before copying.
func copyBytesWithLeaseContext(ctx context.Context, source []byte, lease *parserAllocationLease) ([]byte, error) {
	if err := lease.acquire(ctx, parserAllocationUnits(len(source))); err != nil {
		return nil, err
	}
	return copyBytesContext(ctx, source)
}

// copyStringWithLeaseContext reserves retained dictionary-key bytes before
// growing the string builder.
func copyStringWithLeaseContext(ctx context.Context, source []byte, lease *parserAllocationLease) (string, error) {
	if err := lease.acquire(ctx, parserAllocationUnits(len(source))); err != nil {
		return "", err
	}
	return copyStringContext(ctx, source)
}

// copyBytesContext duplicates token payloads without making a large
// attacker-controlled copy an uninterruptible parser operation.
func copyBytesContext(ctx context.Context, source []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(source) == 0 {
		return []byte{}, nil
	}
	result := make([]byte, len(source))
	const chunkSize = 16 << 10
	for offset := 0; offset < len(source); offset += chunkSize {
		if offset > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		end := offset + chunkSize
		if end > len(source) {
			end = len(source)
		}
		copy(result[offset:end], source[offset:end])
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// copyStringContext materializes attacker-controlled dictionary keys without
// making a large byte-to-string conversion an uninterruptible parser operation.
func copyStringContext(ctx context.Context, source []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(source) == 0 {
		return "", nil
	}

	var builder strings.Builder
	builder.Grow(len(source))
	if err := ctx.Err(); err != nil {
		return "", err
	}

	const chunkSize = 16 << 10
	for offset := 0; offset < len(source); offset += chunkSize {
		if offset > 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		end := offset + chunkSize
		if end > len(source) {
			end = len(source)
		}
		builder.Write(source[offset:end])
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return builder.String(), nil
}

// isIntegerTokenContext classifies a numeric token without allowing a long
// raw spelling to make parser cancellation unresponsive.
func isIntegerTokenContext(ctx context.Context, t Token) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if t.Kind != TokenNumber || math.Trunc(t.Number) != t.Number {
		return false, nil
	}
	for i, value := range t.Raw {
		if i > 0 && i%(1<<10) == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		if value == '.' {
			return false, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return true, nil
}

func (p *Parser) peek(n int) (Token, error) {
	if n < 0 || n >= maxParserLookaheadTokens {
		return Token{}, fmt.Errorf("%w: parser lookahead exceeds limit %d", ErrResourceLimit, maxParserLookaheadTokens)
	}
	for len(p.buf) <= n {
		t, err := p.lexer.NextContext(p.ctx)
		if err != nil {
			return Token{}, err
		}
		if len(p.buf) == cap(p.buf) {
			if err := p.growLookaheadBuffer(); err != nil {
				return Token{}, err
			}
		}
		p.buf = append(p.buf, t)
	}
	return p.buf[n], nil
}

// appendDictionaryPath grows parser-only nesting scratch under PAU before
// allocating a replacement backing array. The path never escapes the parser.
// reserveParserMetadataMapEntry accounts for one parser-owned token metadata
// map header (once) and one entry before the corresponding map allocation.
func (p *Parser) reserveParserMetadataMapEntry(initialized *bool) error {
	if !*initialized {
		if err := p.allocation.acquire(p.ctx, parserPAUMapHeader); err != nil {
			return err
		}
		*initialized = true
	}
	return p.allocation.acquire(p.ctx, parserPAUMapEntry)
}

// appendParserDirectToken grows the retained top-level-array token capture
// under the parse lease. The lease remains live through Resolver detachment;
// old backing capacity is released only after the replacement is installed.
// appendParserArrayValue grows retained Array backing storage under the
// parse lease. The replacement is admitted before allocation, and the old
// reservation is returned only after the replacement has been installed.
func (p *Parser) appendParserArrayValue(values Array, reservedCapacity int, reservation *func(), value Object) (Array, int, error) {
	if reservation == nil {
		return values, reservedCapacity, fmt.Errorf("nil array reservation")
	}
	nextCapacity, err := nextParserAllocationCapacity(reservedCapacity, len(values)+1, p.opts.MaxArrayElements)
	if err != nil {
		return values, reservedCapacity, err
	}
	if nextCapacity != reservedCapacity {
		units, err := parserAllocationUnitsForCapacity(nextCapacity, parserPAUArraySlot)
		if err != nil {
			return values, reservedCapacity, err
		}
		reserve, err := p.allocation.acquireTemporary(p.ctx, units)
		if err != nil {
			return values, reservedCapacity, err
		}
		installed := false
		defer func() {
			if !installed {
				reserve()
			}
		}()
		grown := make(Array, len(values), nextCapacity)
		copy(grown, values)
		if err := p.ctx.Err(); err != nil {
			return values, reservedCapacity, err
		}
		oldReservation := *reservation
		*reservation = reserve
		reservedCapacity = nextCapacity
		values = grown
		installed = true
		if oldReservation != nil {
			oldReservation()
		}
	}
	return append(values, value), reservedCapacity, nil
}

func (p *Parser) appendParserDirectToken(tokens []Token, reservedCapacity int, reservation *func(), token Token) ([]Token, int, error) {
	if reservation == nil {
		return nil, reservedCapacity, fmt.Errorf("nil direct-token reservation")
	}
	nextCapacity, err := nextParserAllocationCapacity(reservedCapacity, len(tokens)+1, p.opts.MaxArrayElements)
	if err != nil {
		return tokens, reservedCapacity, err
	}
	if nextCapacity != reservedCapacity {
		units, err := parserAllocationUnitsForCapacity(nextCapacity, parserPAUTokenSlot)
		if err != nil {
			return tokens, reservedCapacity, err
		}
		reserve, err := p.allocation.acquireTemporary(p.ctx, units)
		if err != nil {
			return tokens, reservedCapacity, err
		}
		installed := false
		defer func() {
			if !installed {
				reserve()
			}
		}()
		grown := make([]Token, len(tokens), nextCapacity)
		copy(grown, tokens)
		if err := p.ctx.Err(); err != nil {
			return tokens, reservedCapacity, err
		}
		oldReservation := *reservation
		*reservation = reserve
		reservedCapacity = nextCapacity
		tokens = grown
		installed = true
		if oldReservation != nil {
			oldReservation()
		}
	}
	return append(tokens, token), reservedCapacity, nil
}


func (p *Parser) appendDictionaryPath(name string) error {
	nextCapacity, err := nextParserAllocationCapacity(p.dictionaryPathCapacity, len(p.dictionaryPath)+1, int(^uint(0)>>1))
	if err != nil {
		return err
	}
	if nextCapacity != p.dictionaryPathCapacity {
		units, err := parserAllocationUnitsForCapacity(nextCapacity, parserPAUArraySlot)
		if err != nil {
			return err
		}
		reserve, err := p.allocation.acquireTemporary(p.ctx, units)
		if err != nil {
			return err
		}
		installed := false
		defer func() {
			if !installed {
				reserve()
			}
		}()
		grown := make([]string, len(p.dictionaryPath), nextCapacity)
		copy(grown, p.dictionaryPath)
		if err := p.ctx.Err(); err != nil {
			return err
		}
		oldReservation := p.dictionaryPathReservation
		p.dictionaryPath = grown
		p.dictionaryPathReservation = reserve
		p.dictionaryPathCapacity = nextCapacity
		installed = true
		if oldReservation != nil {
			oldReservation()
		}
	}
	p.dictionaryPath = append(p.dictionaryPath, name)
	return nil
}

// releaseDictionaryPathReservation ends the parser-only nesting scratch lifetime.
func (p *Parser) releaseDictionaryPathReservation() {
	if p == nil {
		return
	}
	if p.dictionaryPathReservation != nil {
		p.dictionaryPathReservation()
		p.dictionaryPathReservation = nil
	}
	p.dictionaryPath = nil
	p.dictionaryPathCapacity = 0
}

func (p *Parser) growLookaheadBuffer() error {
	nextCapacity, err := nextParserAllocationCapacity(p.bufReservedCapacity, len(p.buf)+1, maxParserLookaheadTokens)
	if err != nil {
		return err
	}
	units, err := parserAllocationUnitsForCapacity(nextCapacity, parserPAUTokenSlot)
	if err != nil {
		return err
	}
	reserve, err := p.allocation.acquireTemporary(p.ctx, units)
	if err != nil {
		return err
	}
	installed := false
	defer func() {
		if !installed {
			reserve()
		}
	}()
	grown := make([]Token, len(p.buf), nextCapacity)
	copy(grown, p.buf)
	if err := p.ctx.Err(); err != nil {
		return err
	}
	oldReservation := p.bufReservation
	p.buf = grown
	p.bufReservation = reserve
	p.bufReservedCapacity = nextCapacity
	installed = true
	if oldReservation != nil {
		oldReservation()
	}
	return nil
}
func (p *Parser) next() (Token, error) {
	if err := p.ctx.Err(); err != nil {
		return Token{}, err
	}
	if len(p.buf) > 0 {
		t := p.buf[0]
		p.buf = p.buf[1:]
		return t, nil
	}
	return p.lexer.NextContext(p.ctx)
}

// StreamLengthResolver resolves an indirect /Length reference to a direct integer.
type StreamLengthResolver func(Reference) (Number, error)

// ParseIndirectObject parses a numbered object wrapper.
func ParseIndirectObject(data []byte, opts ParserOptions) (IndirectObject, error) {
	return ParseIndirectObjectContext(context.Background(), data, opts)
}

// ParseIndirectObjectContext parses one numbered object wrapper and observes
// cancellation while lexing and traversing nested arrays and dictionaries.
func ParseIndirectObjectContext(ctx context.Context, data []byte, opts ParserOptions) (IndirectObject, error) {
	return parseIndirectObjectWithLengthResolverContext(ctx, data, opts, true, nil)
}

// ParseIndirectObjectPrefixWithLengthResolver parses one indirect object and
// permits /Length to be an indirect reference.
func ParseIndirectObjectPrefixWithLengthResolver(data []byte, opts ParserOptions, resolve StreamLengthResolver) (IndirectObject, error) {
	return ParseIndirectObjectPrefixWithLengthResolverContext(context.Background(), data, opts, resolve)
}

// ParseIndirectObjectPrefixWithLengthResolverContext parses one indirect object,
// permits an indirect /Length reference, and observes caller cancellation.
func ParseIndirectObjectPrefixWithLengthResolverContext(ctx context.Context, data []byte, opts ParserOptions, resolve StreamLengthResolver) (IndirectObject, error) {
	return parseIndirectObjectWithLengthResolverContext(ctx, data, opts, false, resolve)
}

// ParseIndirectObjectPrefix parses one indirect object and returns its source
// range while allowing following bytes in the supplied window.
func ParseIndirectObjectPrefix(data []byte, opts ParserOptions) (IndirectObject, error) {
	return ParseIndirectObjectPrefixContext(context.Background(), data, opts)
}

// ParseIndirectObjectPrefixContext parses one indirect object prefix while
// observing cancellation during object parsing.
func ParseIndirectObjectPrefixContext(ctx context.Context, data []byte, opts ParserOptions) (IndirectObject, error) {
	return parseIndirectObjectWithLengthResolverContext(ctx, data, opts, false, nil)
}

func parseIndirectObject(data []byte, opts ParserOptions, requireEOF bool) (IndirectObject, error) {
	return parseIndirectObjectWithLengthResolverContext(context.Background(), data, opts, requireEOF, nil)
}

func parseIndirectObjectWithLengthResolver(data []byte, opts ParserOptions, requireEOF bool, resolve StreamLengthResolver) (IndirectObject, error) {
	return parseIndirectObjectWithLengthResolverContext(context.Background(), data, opts, requireEOF, resolve)
}

func parseIndirectObjectWithLengthResolverContext(ctx context.Context, data []byte, opts ParserOptions, requireEOF bool, resolve StreamLengthResolver) (IndirectObject, error) {
	return parseIndirectObjectWithAllocationLeaseContext(ctx, data, opts, requireEOF, resolve, nil)
}

// parseIndirectObjectWithAllocationLeaseContext lets resolver-owned callers
// retain decoded token reservations until source-window-backed token data has
// been detached from the returned indirect object.
func parseIndirectObjectWithAllocationLeaseContext(ctx context.Context, data []byte, opts ParserOptions, requireEOF bool, resolve StreamLengthResolver, lease *parserAllocationLease) (IndirectObject, error) {
	if ctx == nil {
		return IndirectObject{}, fmt.Errorf("nil context")
	}
	if err := ctx.Err(); err != nil {
		return IndirectObject{}, err
	}
	p := newParserWithAllocationLease(data, opts, lease)
	p.ctx = ctx
	defer p.releaseLookaheadReservation()
	defer p.releaseDictionaryPathReservation()
	objectNumber, err := p.next()
	if err != nil {
		return IndirectObject{}, err
	}
	generation, err := p.next()
	if err != nil {
		return IndirectObject{}, err
	}
	objKeyword, err := p.next()
	if err != nil {
		return IndirectObject{}, err
	}
	objectNumberIsInteger, err := isIntegerTokenContext(ctx, objectNumber)
	if err != nil {
		return IndirectObject{}, err
	}
	if !objectNumberIsInteger || objectNumber.Number <= 0 || objectNumber.Number > math.MaxUint32 {
		return IndirectObject{}, fmt.Errorf("invalid indirect object number at byte %d", objectNumber.Offset)
	}
	generationIsInteger, err := isIntegerTokenContext(ctx, generation)
	if err != nil {
		return IndirectObject{}, err
	}
	if !generationIsInteger || generation.Number < 0 || generation.Number > math.MaxUint16 {
		return IndirectObject{}, fmt.Errorf("invalid indirect object generation at byte %d", generation.Offset)
	}
	if objKeyword.Kind != TokenKeyword || !rawKeywordEquals(objKeyword.Raw, "obj") {
		return IndirectObject{}, fmt.Errorf("expected obj keyword at byte %d", objKeyword.Offset)
	}
	valueToken, err := p.peek(0)
	if err != nil {
		return IndirectObject{}, err
	}
	value, err := p.parse(0)
	if err != nil {
		return IndirectObject{}, err
	}
	next, err := p.peek(0)
	if err != nil {
		return IndirectObject{}, err
	}
	if next.Kind == TokenKeyword && rawKeywordEquals(next.Raw, "stream") {
		dict, ok := value.(Dictionary)
		if !ok {
			return IndirectObject{}, fmt.Errorf("stream marker must follow a dictionary at byte %d", next.Offset)
		}
		lengthValue, exists := dict["Length"]
		if !exists {
			return IndirectObject{}, fmt.Errorf("stream dictionary has no /Length at byte %d", next.Offset)
		}
		lengthNumber, ok := lengthValue.(Number)
		if ok {
			lengthToken, tokenOK := p.topLevelIntegerTokens["Length"]
			exactLength, exactOK := exactUnsignedIntegerToken(lengthToken, math.MaxInt64)
			if !tokenOK || !exactOK || lengthNumber < 0 || uint64(lengthNumber) != exactLength {
				return IndirectObject{}, fmt.Errorf("stream /Length must be an exact non-negative integer at byte %d", next.Offset)
			}
		}
		if !ok {
			lengthRef, isReference := lengthValue.(Reference)
			if !isReference || resolve == nil {
				return IndirectObject{}, fmt.Errorf("stream /Length must be a non-negative integer or resolvable reference at byte %d", next.Offset)
			}
			lengthNumber, err = resolve(lengthRef)
			// The resolver is caller-provided code and may take time while the
			// caller is canceled. Cancellation observed when it returns takes
			// precedence over either its diagnostic or a resolved length.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return IndirectObject{}, ctxErr
			}
			if err != nil {
				return IndirectObject{}, fmt.Errorf("resolve stream /Length reference %d %d: %w", lengthRef.ObjectNumber, lengthRef.Generation, err)
			}
		}
		if lengthNumber < 0 || math.Trunc(float64(lengthNumber)) != float64(lengthNumber) {
			return IndirectObject{}, fmt.Errorf("stream /Length must resolve to a non-negative integer at byte %d", next.Offset)
		}
		numericLength := float64(lengthNumber)
		maxInt := int(^uint(0) >> 1)
		if numericLength >= float64(maxInt) {
			return IndirectObject{}, fmt.Errorf("stream data truncated at byte %d", next.Offset)
		}
		// PDF numbers are float64-backed, but stream limits are integer byte
		// budgets. Compare only after proving the value is safely convertible.
		if int64(lengthNumber) > int64(p.opts.MaxStreamBytes) {
			return IndirectObject{}, fmt.Errorf("%w: stream length exceeds limit %d at byte %d", ErrResourceLimit, p.opts.MaxStreamBytes, next.Offset)
		}
		// Consume the stream keyword, then require the EOL that introduces data.
		_, _ = p.next()
		dataStart := next.End
		if dataStart >= len(data) {
			return IndirectObject{}, fmt.Errorf("missing EOL after stream at byte %d", next.Offset)
		}
		switch data[dataStart] {
		case '\r':
			dataStart++
			if dataStart < len(data) && data[dataStart] == '\n' {
				dataStart++
			}
		case '\n':
			dataStart++
		default:
			return IndirectObject{}, fmt.Errorf("stream keyword must be followed by EOL at byte %d", next.End)
		}
		// Check the source window before converting the PDF number to int.
		// float64(MaxInt) rounds up on 64-bit platforms, so a direct int
		// conversion at that boundary can wrap to a negative value.
		if numericLength > float64(len(data)-dataStart) {
			return IndirectObject{}, fmt.Errorf("stream data truncated at byte %d", dataStart)
		}
		length := int(numericLength)
		if length > len(data)-dataStart {
			return IndirectObject{}, fmt.Errorf("stream data truncated at byte %d", dataStart)
		}
		dataEnd := dataStart + length
		markerStart := dataEnd
		// The EOL immediately before endstream is syntax, not stream data.
		if markerStart < len(data) && data[markerStart] == '\r' {
			markerStart++
			if markerStart < len(data) && data[markerStart] == '\n' {
				markerStart++
			}
		} else if markerStart < len(data) && data[markerStart] == '\n' {
			markerStart++
		}
		if !hasKeywordAt(data, markerStart, "endstream") {
			return IndirectObject{}, fmt.Errorf("expected endstream at byte %d (declared stream length %d)", markerStart, length)
		}
		streamEnd := markerStart + len("endstream")
		if p.topLevelIntegerTokens == nil {
			// A non-nil token map distinguishes parsed streams with no direct
			// integer-valued dictionary entries from caller-constructed streams.
			if err := p.reserveParserMetadataMapEntry(&p.topLevelIntegerMapReserved); err != nil {
				return IndirectObject{}, err
			}
			p.topLevelIntegerTokens = make(map[string]Token)
		}
		value = Stream{Dictionary: dict, Data: data[dataStart:dataEnd], DataOffset: dataStart, IntegerTokens: p.topLevelIntegerTokens, ArrayIntegerTokens: p.topLevelArrayTokens, NestedIntegerTokens: p.nestedIntegerTokens}
		// Resume tokenization after the raw binary region.
		p.lexer.pos = streamEnd
		p.buf = nil
	}
	endobj, err := p.next()
	if err != nil {
		return IndirectObject{}, err
	}
	if endobj.Kind != TokenKeyword || !rawKeywordEquals(endobj.Raw, "endobj") {
		if len(endobj.Raw) > maxParserErrorPreviewBytes {
			return IndirectObject{}, fmt.Errorf("expected endobj at byte %d: got kind=%d raw=%q...", endobj.Offset, endobj.Kind, endobj.Raw[:maxParserErrorPreviewBytes])
		}
		return IndirectObject{}, fmt.Errorf("expected endobj at byte %d: got kind=%d raw=%q", endobj.Offset, endobj.Kind, endobj.Raw)
	}
	if requireEOF {
		eof, err := p.next()
		if err != nil {
			return IndirectObject{}, err
		}
		if eof.Kind != TokenEOF {
			return IndirectObject{}, fmt.Errorf("unexpected trailing token at byte %d", eof.Offset)
		}
	}
	// Do not publish a fully parsed object if cancellation became observable
	// after the final token was consumed (including prefix parsing).
	if err := ctx.Err(); err != nil {
		return IndirectObject{}, err
	}
	// Tokens expose their original spelling for exact numeric validation.
	// Copy those short spellings before returning so a retained object does
	// not keep the complete parser input alive through Token.Raw subslices.
	valueToken, err = detachTokenRawWithLeaseContext(ctx, valueToken, lease)
	if err != nil {
		return IndirectObject{}, err
	}
	if stream, ok := value.(Stream); ok {
		if err := detachTokenMapRawWithLeaseContext(ctx, stream.IntegerTokens, lease); err != nil {
			return IndirectObject{}, err
		}
		if err := detachTokenSliceMapRawWithReservationsContext(ctx, stream.ArrayIntegerTokens, lease, p.topLevelArrayReservations); err != nil {
			return IndirectObject{}, err
		}
		if err := detachTokenMapRawWithLeaseContext(ctx, stream.NestedIntegerTokens, lease); err != nil {
			return IndirectObject{}, err
		}
		value = stream
	} else {
		// Direct-token captures are parser scratch for non-stream objects and
		// never escape through the returned object graph.
		for _, release := range p.topLevelArrayReservations {
			if release != nil {
				release()
			}
		}
	}
	// Detachment is part of parsing, not post-publication bookkeeping. Do not
	// return an object if cancellation arrives during the final retained-token
	// copies.
	if err := ctx.Err(); err != nil {
		return IndirectObject{}, err
	}
	return IndirectObject{
		ObjectNumber: uint32(objectNumber.Number),
		Generation:   uint16(generation.Number),
		Value:        value,
		Offset:       objectNumber.Offset,
		End:          endobj.End,
		ValueToken:   valueToken,
	}, nil
}

// hasKeywordAt verifies an exact keyword and its PDF token boundary.
func hasKeywordAt(data []byte, offset int, keyword string) bool {
	if offset < 0 || offset+len(keyword) > len(data) {
		return false
	}
	if string(data[offset:offset+len(keyword)]) != keyword {
		return false
	}
	end := offset + len(keyword)
	return end == len(data) || isDelimiterOrSpace(data[end])
}
