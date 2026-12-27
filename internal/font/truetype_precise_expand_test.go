package font

import (
	"math"
	"testing"
)

func TestExpandTrueTypeGlyphPrecisePreservesNestedFractions(t *testing.T) {
	child:=simpleGlyphFixture()
	inner:=compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale,0,[]byte{0,0,0,0},[]int16{8192})
	outer:=compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY|trueTypeCompositeHaveScale,1,[]byte{0,0,0,0},[]int16{8192})
	sfnt,loca:=makeExpansionFixture(t,child,inner,outer)
	precise,err:=ExpandTrueTypeGlyphPrecise(sfnt,loca,2,TrueTypeGlyphExpansionOptions{})
	if err!=nil { t.Fatal(err) }
	if len(precise.Points)!=2 { t.Fatalf("got %d points; want 2",len(precise.Points)) }
	if math.Abs(precise.Points[1].X-2.5)>1e-9 || math.Abs(precise.Points[1].Y-2.5)>1e-9 { t.Fatalf("nested precise point = %+v; want (2.5,2.5)",precise.Points[1]) }
	legacy,err:=ExpandTrueTypeGlyph(sfnt,loca,2,TrueTypeGlyphExpansionOptions{})
	if err!=nil { t.Fatal(err) }
	if legacy.Points[1].X!=3 || legacy.Points[1].Y!=3 { t.Fatalf("legacy rounded point = %+v; want (3,3)",legacy.Points[1]) }
}

func TestTrueTypePreciseGlyphPathKeepsFractionalControlPoints(t *testing.T) {
	glyph:=&TrueTypePreciseGlyph{NumberOfContours:1,Points:[]TrueTypePreciseGlyphPoint{{X:0.25,Y:0.5,OnCurve:false},{X:10.75,Y:0.5,OnCurve:false},{X:10.75,Y:10.25,OnCurve:true}},ContourEnds:[]uint16{2}}
	path,err:=TrueTypePreciseGlyphPath(glyph)
	if err!=nil { t.Fatal(err) }
	found:=false
	for _,segment:=range path.Segments {
		if segment.Kind==TrueTypePathQuadratic && segment.Control==(TrueTypePathPoint{X:0.25,Y:0.5}) { found=true }
	}
	if !found { t.Fatalf("fractional control point was lost: %+v",path.Segments) }
}

func TestExpandTrueTypeGlyphPreciseRejectsInvalidInputsAndBudgets(t *testing.T) {
	if _,err:=ExpandTrueTypeGlyphPrecise(nil,nil,0,TrueTypeGlyphExpansionOptions{}); err==nil { t.Fatal("expected nil input rejection") }
	child:=simpleGlyphFixture()
	parent:=compositeRecord(trueTypeCompositeArgWords|trueTypeCompositeArgsXY,0,[]byte{0,0,0,0},nil)
	sfnt,loca:=makeExpansionFixture(t,child,parent,nil)
	if _,err:=ExpandTrueTypeGlyphPrecise(sfnt,loca,1,TrueTypeGlyphExpansionOptions{MaxTotalPoints:1}); err==nil { t.Fatal("expected total point budget rejection") }
}
