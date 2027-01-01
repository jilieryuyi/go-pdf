package font

import (
	"encoding/binary"
	"math"
	"testing"
)

// FuzzTrueTypePathGeometryBounds exercises affine transforms and quadratic
// bounds with arbitrary IEEE-754 values, including subnormals, infinities,
// NaNs, and magnitudes near the representable limits. The generated path is
// structurally closed and capped at 30 segments so fuzz input cannot create
// an unbounded test allocation.
func FuzzTrueTypePathGeometryBounds(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("finite affine transform and quadratic contour"))
	f.Add([]byte{
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xef, 0x7f,
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf0, 0xff,
	})

	f.Fuzz(func(t *testing.T, data []byte) {
		cursor := 0
		readByte := func() byte {
			if cursor >= len(data) {
				return 0
			}
			value := data[cursor]
			cursor++
			return value
		}
		readFloat := func() float64 {
			var bits uint64
			if len(data)-cursor >= 8 {
				bits = binary.LittleEndian.Uint64(data[cursor : cursor+8])
				cursor += 8
			}
			return math.Float64frombits(bits)
		}

		transform := TrueTypePathTransform{
			A: readFloat(), B: readFloat(), C: readFloat(),
			D: readFloat(), E: readFloat(), F: readFloat(),
		}
		path := &TrueTypePath{}
		contours := int(readByte()%5) + 1
		for contour := 0; contour < contours; contour++ {
			path.Segments = append(path.Segments, TrueTypePathSegment{
				Kind: TrueTypePathMove,
				End:  TrueTypePathPoint{X: readFloat(), Y: readFloat()},
			})
			segments := int(readByte()%4) + 1
			for i := 0; i < segments; i++ {
				segment := TrueTypePathSegment{End: TrueTypePathPoint{X: readFloat(), Y: readFloat()}}
				if readByte()&1 != 0 {
					segment.Kind = TrueTypePathQuadratic
					segment.Control = TrueTypePathPoint{X: readFloat(), Y: readFloat()}
				} else {
					segment.Kind = TrueTypePathLine
				}
				path.Segments = append(path.Segments, segment)
			}
			path.Segments = append(path.Segments, TrueTypePathSegment{Kind: TrueTypePathClose})
		}

		original := append([]TrueTypePathSegment(nil), path.Segments...)
		transformed, err := path.Transform(transform)
		if err == nil {
			if transformed == nil || len(transformed.Segments) != len(path.Segments) {
				t.Fatal("successful transform changed the path segment count")
			}
			for i, segment := range transformed.Segments {
				if segment.Kind == TrueTypePathClose {
					continue
				}
				if !isFiniteTrueType(segment.End.X) || !isFiniteTrueType(segment.End.Y) {
					t.Fatalf("successful transform produced non-finite endpoint at segment %d", i)
				}
				if segment.Kind == TrueTypePathQuadratic &&
					(!isFiniteTrueType(segment.Control.X) || !isFiniteTrueType(segment.Control.Y)) {
					t.Fatalf("successful transform produced non-finite control point at segment %d", i)
				}
			}
		}
		for i := range original {
			if path.Segments[i] != original[i] {
				t.Fatalf("Transform mutated source segment %d", i)
			}
		}

		if bounds, ok := path.Bounds(); ok {
			if !isFiniteTrueType(bounds.MinX) || !isFiniteTrueType(bounds.MinY) ||
				!isFiniteTrueType(bounds.MaxX) || !isFiniteTrueType(bounds.MaxY) ||
				bounds.MinX > bounds.MaxX || bounds.MinY > bounds.MaxY {
				t.Fatalf("Bounds returned invalid rectangle: %+v", bounds)
			}
		}
	})
}
