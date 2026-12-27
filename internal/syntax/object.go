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
	Offset       int
	End          int
}
