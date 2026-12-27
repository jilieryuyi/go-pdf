package display

import (
	"errors"
	"math"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func TestClipStackIntersectsSuccessivePaths(t *testing.T) {
	first:=&Path{Clip:true,Contours:[]Contour{{Points:[]geometry.Point{{X: 0, Y: 0},{X: 10, Y: 0},{X: 10, Y: 10},{X: 0, Y: 10}}}}}
	second:=&Path{Clip:true,Contours:[]Contour{{Points:[]geometry.Point{{X: 5, Y: 0},{X: 15, Y: 0},{X: 15, Y: 10},{X: 5, Y: 10}}}}}
	stack:=NewClipStack(4)
	if !stack.ContainsPoint(geometry.Point{X: 2, Y: 5}) { t.Fatal("empty clip stack should be unrestricted") }
	if err:=stack.Push(first);err!=nil{t.Fatal(err)}
	if err:=stack.Push(second);err!=nil{t.Fatal(err)}
	if stack.Len()!=2 { t.Fatalf("clip depth=%d, want 2",stack.Len()) }
	if !stack.ContainsPoint(geometry.Point{X: 7, Y: 5}) { t.Fatal("intersection point rejected") }
	if stack.ContainsPoint(geometry.Point{X: 2, Y: 5}) || stack.ContainsPoint(geometry.Point{X: 12, Y: 5}) {
		t.Fatal("point outside one of the active clips was accepted")
	}
}

func TestClipStackSnapshotsAndReset(t *testing.T) {
	source:=&Path{Clip:true,Contours:[]Contour{{Points:[]geometry.Point{{X: 0, Y: 0},{X: 10, Y: 0},{X: 10, Y: 10},{X: 0, Y: 10}}}}}
	stack:=NewClipStack(1)
	if err:=stack.Push(source);err!=nil{t.Fatal(err)}
	source.Contours[0].Points[0]=geometry.Point{X: 100, Y: 100}
	if !stack.ContainsPoint(geometry.Point{X: 5, Y: 5}) { t.Fatal("source mutation changed stored clip snapshot") }
	stack.Reset()
	if stack.Len()!=0 || !stack.ContainsPoint(geometry.Point{X: 500, Y: 500}) { t.Fatal("reset did not restore unrestricted clip") }
}

func TestClipStackRejectsInvalidPushAndDepth(t *testing.T) {
	stack:=NewClipStack(1)
	if err:=stack.Push(&Path{Fill:true});err==nil{t.Fatal("non-clip path accepted")}
	clip:=&Path{Clip:true,Contours:[]Contour{{Points:[]geometry.Point{{X: 0, Y: 0},{X: 1, Y: 0},{X: 1, Y: 1}}}}}
	if err:=stack.Push(clip);err!=nil{t.Fatal(err)}
	if err:=stack.Push(clip);err==nil{t.Fatal("clip depth limit ignored")}
	if (*ClipStack)(nil).ContainsPoint(geometry.Point{}) { t.Fatal("nil stack must not contain points") }
}

func TestClipStackSaveRestore(t *testing.T) {
	stack:=NewClipStack(4)
	outer:=&Path{Clip:true,Contours:[]Contour{{Points:[]geometry.Point{{X: 0, Y: 0},{X: 10, Y: 0},{X: 10, Y: 10},{X: 0, Y: 10}}}}}
	inner:=&Path{Clip:true,Contours:[]Contour{{Points:[]geometry.Point{{X: 2, Y: 2},{X: 8, Y: 2},{X: 8, Y: 8},{X: 2, Y: 8}}}}}
	if err:=stack.Push(outer);err!=nil{t.Fatal(err)}
	if err:=stack.Save();err!=nil{t.Fatal(err)}
	if err:=stack.Push(inner);err!=nil{t.Fatal(err)}
	if stack.Len()!=2{t.Fatalf("depth=%d, want 2",stack.Len())}
	if err:=stack.Restore();err!=nil{t.Fatal(err)}
	if stack.Len()!=1{t.Fatalf("restored depth=%d, want 1",stack.Len())}
	if !stack.ContainsPoint(geometry.Point{X: 1, Y: 1}){t.Fatal("restored outer clip should include point")}
	if err:=stack.Restore();err==nil{t.Fatal("restore underflow should fail")}
}

func TestClipStackRejectsNonFiniteQueryEvenWhenUnrestricted(t *testing.T) {
	stack:=NewClipStack(0)
	for _,point:=range []geometry.Point{
		{X:math.NaN(),Y:0},
		{X:0,Y:math.NaN()},
		{X:math.Inf(1),Y:0},
		{X:0,Y:math.Inf(-1)},
	} {
		if stack.ContainsPoint(point) {
			t.Fatalf("unrestricted clip accepted non-finite point: %#v",point)
		}
	}
	if !stack.ContainsPoint(geometry.Point{X:1,Y:-1}) {
		t.Fatal("unrestricted clip rejected finite point")
	}
}


func TestClipStackGeometryBudgetAndRestore(t *testing.T) {
	// Each four-point contour costs five units (four points plus one
	// contour descriptor). The budget permits two active clips, but not
	// three; Restore must release the inner clip's retained geometry.
	stack := NewClipStackWithLimits(4, 10)
	outer := &Path{Clip: true, Contours: []Contour{{Points: []geometry.Point{{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4}}}}}
	inner := &Path{Clip: true, Contours: []Contour{{Points: []geometry.Point{{X: 1, Y: 1}, {X: 3, Y: 1}, {X: 3, Y: 3}, {X: 1, Y: 3}}}}}
	if err := stack.Push(outer); err != nil { t.Fatal(err) } // 5 units
	if err := stack.Save(); err != nil { t.Fatal(err) }
	if err := stack.Push(inner); err != nil { t.Fatalf("second clip should fit budget: %v", err) } // 10 units total
	if err := stack.Push(inner); err == nil || !errors.Is(err, ErrClipResourceLimit) {
		t.Fatalf("push beyond aggregate geometry budget = %v, want ErrClipResourceLimit", err)
	}
	if stack.Len() != 2 { t.Fatalf("failed push changed stack depth: %d", stack.Len()) }
	if err := stack.Restore(); err != nil { t.Fatal(err) }
	if stack.Len() != 1 { t.Fatalf("restore retained inner clip: depth=%d, want 1", stack.Len()) }
	if err := stack.Push(inner); err != nil { t.Fatalf("restore did not release geometry budget: %v", err) }
	if stack.Len() != 2 { t.Fatalf("push after restore depth=%d, want 2", stack.Len()) }
}

func TestClipStackGeometryBudgetIncludesEmptyContours(t *testing.T) {
	stack := NewClipStackWithLimits(4, 2)
	clip := &Path{Clip: true, Contours: []Contour{{}, {}}}
	if err := stack.Push(clip); err != nil { t.Fatal(err) }
	if err := stack.Push(&Path{Clip: true, Contours: []Contour{{}}}); !errors.Is(err, ErrClipResourceLimit) {
		t.Fatalf("empty contour descriptors escaped geometry budget: %v", err)
	}
	stack.Reset()
	if err := stack.Push(&Path{Clip: true, Contours: []Contour{{}, {}}}); err != nil {
		t.Fatalf("reset did not release geometry budget: %v", err)
	}
}

func TestClipStackRejectsGeometryBudgetOverflowWithoutMutation(t *testing.T) {
	stack := NewClipStackWithLimits(2, 3)
	clip := &Path{Clip: true, Contours: []Contour{{Points: []geometry.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}}}}}
	if err := stack.Push(clip); !errors.Is(err, ErrClipResourceLimit) { t.Fatalf("push error = %v", err) }
	if stack.Len() != 0 { t.Fatalf("rejected push changed stack: %d", stack.Len()) }
}


func TestClipStackSnapshotDropsUnrelatedPathStorage(t *testing.T) {
	source := &Path{
		Clip: true,
		Contours: []Contour{{Points: []geometry.Point{{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 2, Y: 2}}}},
		DashPattern: []float64{1, 2, 3},
		ActiveClips: []ClipRegion{{Contours: []Contour{{Points: []geometry.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}}}}}},
	}
	stack := NewClipStack(2)
	if err := stack.Push(source); err != nil { t.Fatal(err) }
	got := stack.paths[0]
	if got.DashPattern != nil || got.ActiveClips != nil || !got.Clip {
		t.Fatalf("snapshot retained unrelated path state: %#v", got)
	}
}
