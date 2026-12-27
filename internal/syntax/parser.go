package syntax

import (
	"fmt"
	"math"
)

type ParserOptions struct {
	Lexer            LexerOptions
	MaxDepth         int
	MaxArrayElements int
	MaxDictEntries   int
	MaxObjects       int
}

type Parser struct {
	lexer *Lexer
	opts  ParserOptions
	buf   []Token
	objects int
}

func NewParser(data []byte, opts ParserOptions) *Parser {
	if opts.MaxDepth <= 0 { opts.MaxDepth = 128 }
	if opts.MaxArrayElements <= 0 { opts.MaxArrayElements = 1 << 20 }
	if opts.MaxDictEntries <= 0 { opts.MaxDictEntries = 1 << 20 }
	if opts.MaxObjects <= 0 { opts.MaxObjects = 2_000_000 }
	return &Parser{lexer:NewLexer(data,opts.Lexer),opts:opts}
}

// ParseObject parses exactly one PDF object and rejects trailing non-comment data.
func ParseObject(data []byte, opts ParserOptions) (Object,error) {
	p:=NewParser(data,opts)
	obj,err:=p.parse(0)
	if err!=nil{return nil,err}
	tok,err:=p.next()
	if err!=nil{return nil,err}
	if tok.Kind!=TokenEOF{return nil,fmt.Errorf("unexpected trailing token at byte %d",tok.Offset)}
	return obj,nil
}

func (p *Parser) parse(depth int) (Object,error) {
	p.objects++
	if p.objects > p.opts.MaxObjects { return nil, fmt.Errorf("PDF object count exceeds limit %d", p.opts.MaxObjects) }
	if depth>p.opts.MaxDepth{return nil,fmt.Errorf("PDF object nesting exceeds limit %d",p.opts.MaxDepth)}
	tok,err:=p.next()
	if err!=nil{return nil,err}
	switch tok.Kind {
	case TokenNumber:
		if isIntegerToken(tok) {
			second,e:=p.peek(0); if e!=nil{return nil,e}
			third,e:=p.peek(1); if e!=nil{return nil,e}
			if second.Kind==TokenNumber && third.Kind==TokenKeyword && string(third.Raw)=="R" && isIntegerToken(second) {
				if tok.Number<=0 || tok.Number>math.MaxUint32 || second.Number<0 || second.Number>math.MaxUint16 {
					return nil,fmt.Errorf("indirect reference out of range at byte %d",tok.Offset)
				}
				_,_=p.next(); _,_=p.next()
				return Reference{ObjectNumber:uint32(tok.Number),Generation:uint16(second.Number)},nil
			}
		}
		return Number(tok.Number),nil
	case TokenName:
		return Name(append([]byte(nil),tok.Bytes...)),nil
	case TokenLiteralString,TokenHexString:
		return String(append([]byte(nil),tok.Bytes...)),nil
	case TokenArrayStart:
		out:=make(Array,0)
		for {
			next,e:=p.peek(0); if e!=nil{return nil,e}
			if next.Kind==TokenArrayEnd { _,_=p.next(); return out,nil }
			if next.Kind==TokenEOF{return nil,fmt.Errorf("unterminated array at byte %d",tok.Offset)}
			if len(out)>=p.opts.MaxArrayElements{return nil,fmt.Errorf("array element limit exceeded at byte %d",tok.Offset)}
			v,e:=p.parse(depth+1); if e!=nil{return nil,e}; out=append(out,v)
		}
	case TokenDictStart:
		out:=make(Dictionary)
		for {
			key,e:=p.peek(0); if e!=nil{return nil,e}
			if key.Kind==TokenDictEnd { _,_=p.next(); return out,nil }
			if key.Kind==TokenEOF{return nil,fmt.Errorf("unterminated dictionary at byte %d",tok.Offset)}
			if key.Kind!=TokenName{return nil,fmt.Errorf("dictionary key must be a Name at byte %d",key.Offset)}
			if len(out)>=p.opts.MaxDictEntries{return nil,fmt.Errorf("dictionary entry limit exceeded at byte %d",tok.Offset)}
			_,_=p.next()
			name:=string(key.Bytes)
			if _,exists:=out[name]; exists{return nil,fmt.Errorf("duplicate dictionary key %q at byte %d",name,key.Offset)}
			value,e:=p.parse(depth+1); if e!=nil{return nil,e}
			out[name]=value
		}
	case TokenKeyword:
		switch string(tok.Raw) {
		case "null": return Null{},nil
		case "true": return Boolean(true),nil
		case "false": return Boolean(false),nil
		default: return nil,fmt.Errorf("unexpected keyword %q at byte %d",tok.Raw,tok.Offset)
		}
	case TokenArrayEnd,TokenDictEnd:
		return nil,fmt.Errorf("unexpected closing delimiter at byte %d",tok.Offset)
	case TokenEOF:
		return nil,fmt.Errorf("expected PDF object at byte %d",tok.Offset)
	default:
		return nil,fmt.Errorf("unsupported token at byte %d",tok.Offset)
	}
}

func isIntegerToken(t Token) bool {
	return t.Kind==TokenNumber && math.Trunc(t.Number)==t.Number && !containsByte(t.Raw,'.')
}
func containsByte(b []byte,c byte) bool { for _,v:=range b {if v==c{return true}}; return false }

func (p *Parser) peek(n int) (Token,error) {
	for len(p.buf)<=n {
		t,err:=p.lexer.Next(); if err!=nil{return Token{},err}
		p.buf=append(p.buf,t)
	}
	return p.buf[n],nil
}
func (p *Parser) next() (Token,error) {
	if len(p.buf)>0 { t:=p.buf[0]; p.buf=p.buf[1:]; return t,nil }
	return p.lexer.Next()
}

// ParseIndirectObject parses a numbered object wrapper. Stream bodies are
// deliberately rejected until the dedicated bounded raw-stream reader lands.
func ParseIndirectObject(data []byte, opts ParserOptions) (IndirectObject, error) {
	p := NewParser(data, opts)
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
	if !isIntegerToken(objectNumber) || objectNumber.Number <= 0 || objectNumber.Number > math.MaxUint32 {
		return IndirectObject{}, fmt.Errorf("invalid indirect object number at byte %d", objectNumber.Offset)
	}
	if !isIntegerToken(generation) || generation.Number < 0 || generation.Number > math.MaxUint16 {
		return IndirectObject{}, fmt.Errorf("invalid indirect object generation at byte %d", generation.Offset)
	}
	if objKeyword.Kind != TokenKeyword || string(objKeyword.Raw) != "obj" {
		return IndirectObject{}, fmt.Errorf("expected obj keyword at byte %d", objKeyword.Offset)
	}
	value, err := p.parse(0)
	if err != nil {
		return IndirectObject{}, err
	}
	next, err := p.peek(0)
	if err != nil {
		return IndirectObject{}, err
	}
	if next.Kind == TokenKeyword && string(next.Raw) == "stream" {
		return IndirectObject{}, fmt.Errorf("stream object at byte %d requires raw stream parser", next.Offset)
	}
	endobj, err := p.next()
	if err != nil {
		return IndirectObject{}, err
	}
	if endobj.Kind != TokenKeyword || string(endobj.Raw) != "endobj" {
		return IndirectObject{}, fmt.Errorf("expected endobj at byte %d", endobj.Offset)
	}
	eof, err := p.next()
	if err != nil {
		return IndirectObject{}, err
	}
	if eof.Kind != TokenEOF {
		return IndirectObject{}, fmt.Errorf("unexpected trailing token at byte %d", eof.Offset)
	}
	return IndirectObject{
		ObjectNumber: uint32(objectNumber.Number),
		Generation: uint16(generation.Number),
		Value: value,
		Offset: objectNumber.Offset,
		End: endobj.End,
	}, nil
}
