package syntax

// Object is one parsed PDF primitive or composite object.
type Object interface{ isPDFObject() }

type Null struct{}
func (Null) isPDFObject() {}

type Boolean bool
func (Boolean) isPDFObject() {}

type Number float64
func (Number) isPDFObject() {}

// Name and String retain PDF bytes; callers must not assume UTF-8.
type Name []byte
func (Name) isPDFObject() {}

type String []byte
func (String) isPDFObject() {}

type Array []Object
func (Array) isPDFObject() {}

// Dictionary keys are decoded PDF Name bytes represented as Go strings.
type Dictionary map[string]Object
func (Dictionary) isPDFObject() {}

// Reference identifies an indirect object without resolving it.
type Reference struct {
	ObjectNumber uint32
	Generation   uint16
}
func (Reference) isPDFObject() {}

// IndirectObject is one numbered PDF object with its source byte range.
type IndirectObject struct {
	ObjectNumber uint32
	Generation   uint16
	Value        Object
	// ValueToken retains the original token that begins this object's value.
	// It lets format-specific consumers validate integer-valued scalars without
	// losing lexical precision through the float64-backed Number type.
	ValueToken   Token
	Offset       int
	End          int
}

// Stream stores the decoded PDF stream dictionary and its original encoded
// bytes. Data may alias the ParseIndirectObject input; callers must treat it as
// read-only for the lifetime of the source buffer. ReferenceResolver returns an
// independent copy of stream data. DataOffset is relative to that input when
// parsed directly, and is an absolute file offset when returned by ObjectResolver.
type Stream struct {
	Dictionary Dictionary
	Data       []byte
	DataOffset int
	// IntegerTokens retains original top-level dictionary integer tokens.
	// It allows format layers to validate offsets without float64 rounding.
	IntegerTokens map[string]Token
	// ArrayIntegerTokens retains original direct-element tokens for top-level dictionary arrays.
	ArrayIntegerTokens map[string][]Token
	// NestedIntegerTokens retains numeric tokens in one-level nested dictionaries,
	// keyed by their top-level and nested dictionary names.
	NestedIntegerTokens map[string]Token
}
func (Stream) isPDFObject() {}
