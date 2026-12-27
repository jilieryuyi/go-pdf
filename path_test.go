package pdf

import (
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func pathOp(name string, values ...ContentValue) ContentOperation {
	return ContentOperation{Name:name,Operands:values}
}
func pathNum(n float64) ContentValue { return ContentValue{Kind:ContentNumber,Number:n} }

func TestTracePathOperationsBuildsAndPaintsCurves(t *testing.T) {
	ops:=[]ContentOperation{
		pathOp("m",pathNum(1),pathNum(2)),
		pathOp("c",pathNum(3),pathNum(4),pathNum(5),pathNum(6),pathNum(7),pathNum(8)),
		pathOp("v",pathNum(9),pathNum(10),pathNum(11),pathNum(12)),
		pathOp("y",pathNum(13),pathNum(14),pathNum(15),pathNum(16)),
		pathOp("S"),
	}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=1||!got[0].Stroke||got[0].Fill||len(got[0].Segments)!=4{t.Fatalf("unexpected path result: %#v",got)}
	curve:=got[0].Segments[2]
	if curve.Points[0]!=(geometry.Point{X:7,Y:8})||curve.Points[2]!=(geometry.Point{X:11,Y:12}){t.Fatalf("v curve points: %#v",curve)}
	last:=got[0].Segments[3]
	if last.Points[1]!=(geometry.Point{X:15,Y:16})||last.Points[2]!=(geometry.Point{X:15,Y:16}){t.Fatalf("y curve points: %#v",last)}
}

func TestTracePathOperationsRectangleFillAndClip(t *testing.T) {
	ops:=[]ContentOperation{
		pathOp("re",pathNum(2),pathNum(3),pathNum(10),pathNum(20)),
		pathOp("W*"),
		pathOp("B*"),
	}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=1{t.Fatalf("paint count = %d",len(got))}
	p:=got[0]
	if !p.Stroke||!p.Fill||!p.EvenOdd||!p.Clip||!p.ClipEvenOdd{t.Fatalf("paint flags: %#v",p)}
	if len(p.Segments)!=5||p.Segments[0].Points[0]!=(geometry.Point{X:2,Y:3})||p.Segments[2].Points[0]!=(geometry.Point{X:12,Y:23}){t.Fatalf("rectangle segments: %#v",p.Segments)}
}

func TestTracePathOperationsAppliesCTMAtConstructionTime(t *testing.T) {
	ops:=[]ContentOperation{
		pathOp("cm",pathNum(2),pathNum(0),pathNum(0),pathNum(3),pathNum(5),pathNum(7)),
		pathOp("m",pathNum(1),pathNum(2)),
		pathOp("l",pathNum(3),pathNum(4)),
		pathOp("f"),
	}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if got[0].Segments[0].Points[0]!=(geometry.Point{X:7,Y:13})||got[0].Segments[1].Points[0]!=(geometry.Point{X:11,Y:19}){t.Fatalf("transformed path: %#v",got[0].Segments)}
}

func TestTracePathOperationsRejectsMalformedAndUnboundedInput(t *testing.T) {
	tests:=[]struct{name string;ops []ContentOperation;depth int}{
		{"line without current point",[]ContentOperation{pathOp("l",pathNum(1),pathNum(2))},0},
		{"wrong cubic arity",[]ContentOperation{pathOp("m",pathNum(0),pathNum(0)),pathOp("c",pathNum(1))},0},
		{"stack underflow",[]ContentOperation{pathOp("Q")},0},
		{"stack budget",[]ContentOperation{pathOp("q"),pathOp("q")},1},
		{"unpainted path",[]ContentOperation{pathOp("m",pathNum(0),pathNum(0))},0},
		{"unbalanced save",[]ContentOperation{pathOp("q")},0},
	}
	for _,tt:=range tests{t.Run(tt.name,func(t *testing.T){if _,err:=tracePathOperations(tt.ops,tt.depth);err==nil{t.Fatal("expected error")}})}
}

func TestTracePathOperationsCloseAndNonzeroFill(t *testing.T) {
	ops:=[]ContentOperation{pathOp("m",pathNum(0),pathNum(0)),pathOp("l",pathNum(5),pathNum(0)),pathOp("h"),pathOp("f")}
	got,err:=tracePathOperations(ops,0);if err!=nil{t.Fatal(err)}
	if len(got)!=1||!got[0].Fill||got[0].EvenOdd||got[0].Segments[2].Kind!=PathClose{t.Fatalf("unexpected closed fill: %#v",got)}
}

func TestTracePathOperationsClipStateFollowsGraphicsSaveRestore(t *testing.T) {
	ops := []ContentOperation{
		pathOp("re", pathNum(0), pathNum(0), pathNum(100), pathNum(100)), pathOp("W"), pathOp("n"),
		pathOp("q"),
		pathOp("re", pathNum(10), pathNum(10), pathNum(20), pathNum(20)), pathOp("W*"), pathOp("n"),
		pathOp("re", pathNum(12), pathNum(12), pathNum(2), pathNum(2)), pathOp("f"),
		pathOp("Q"),
		pathOp("re", pathNum(40), pathNum(40), pathNum(2), pathNum(2)), pathOp("f"),
	}
	got, err := tracePathOperations(ops, 0)
	if err != nil { t.Fatal(err) }
	if len(got) != 4 { t.Fatalf("paint count=%d, want 4", len(got)) }
	if len(got[0].ActiveClips) != 1 || len(got[1].ActiveClips) != 1 { t.Fatal("outer clip was not retained") }
	if len(got[2].ActiveClips) != 2 { t.Fatalf("nested clip depth=%d, want 2", len(got[2].ActiveClips)) }
	if len(got[3].ActiveClips) != 1 { t.Fatalf("Q did not restore outer clip: %d", len(got[3].ActiveClips)) }
	if !got[2].ActiveClips[1].EvenOdd { t.Fatal("W* even-odd rule was not retained") }
}
