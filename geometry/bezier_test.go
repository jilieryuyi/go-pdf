package geometry

import (
	"context"
	"math"
	"time"
	"testing"
)

func TestFlattenCubicStraightLine(t *testing.T) {
	p,err:=FlattenCubic(Point{0,0},Point{1,0},Point{2,0},Point{3,0},0.01,0)
	if err!=nil { t.Fatal(err) }
	if len(p)!=1 || p[0]!=(Point{3,0}) { t.Fatalf("unexpected points: %#v",p) }
}

func TestFlattenCubicAdaptiveAndOrdered(t *testing.T) {
	p,err:=FlattenCubic(Point{0,0},Point{0,10},Point{10,10},Point{10,0},0.1,4096)
	if err!=nil { t.Fatal(err) }
	if len(p)<2 { t.Fatalf("expected subdivision, got %d point(s)",len(p)) }
	if p[len(p)-1]!=(Point{10,0}) { t.Fatalf("last point = %#v",p[len(p)-1]) }
	for i:=1;i<len(p);i++ {
		if p[i].X+1e-9<p[i-1].X { t.Fatalf("points out of order at %d: %#v",i,p) }
	}
}

func TestFlattenCubicRejectsInvalidInputsAndBudget(t *testing.T) {
	base:=[]Point{{0,0},{0,10},{10,10},{10,0}}
	tests:=[]struct{name string;tolerance float64;limit int}{
		{"zero tolerance",0,10},{"negative tolerance",-1,10},{"nan tolerance",math.NaN(),10},{"negative budget",0.1,-1},{"tiny budget",0.000001,1},
	}
	for _,tt:=range tests { t.Run(tt.name,func(t *testing.T) {
		if _,err:=FlattenCubic(base[0],base[1],base[2],base[3],tt.tolerance,tt.limit);err==nil { t.Fatal("expected error") }
	}) }
}

func TestFlattenCubicRejectsNonFiniteControlPoint(t *testing.T) {
	if _,err:=FlattenCubic(Point{math.Inf(1),0},Point{},Point{},Point{},0.1,10);err==nil { t.Fatal("expected error") }
}

func TestFlattenCubicCollinearOvershootIsNotCollapsed(t *testing.T) {
	p,err:=FlattenCubic(Point{0,0},Point{10,0},Point{-10,0},Point{1,0},0.01,4096)
	if err!=nil { t.Fatal(err) }
	if len(p)<2 { t.Fatalf("collinear curve with backtracking collapsed to %d segment",len(p)) }
}

func TestFlattenCubicContextCancelsDuringSubdivision(t *testing.T) {
	ctx := &cancelAtBezierErrContext{cancelAt: 3}
	_, err := FlattenCubicContext(ctx, Point{0, 0}, Point{0, 100}, Point{100, 100}, Point{100, 0}, 0.000001, 4096)
	if err != context.Canceled { t.Fatalf("FlattenCubicContext error = %v, want context.Canceled", err) }
	if ctx.calls != 3 { t.Fatalf("context Err calls = %d, want 3", ctx.calls) }
}

type cancelAtBezierErrContext struct { calls, cancelAt int }
func (c *cancelAtBezierErrContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelAtBezierErrContext) Done() <-chan struct{} { return nil }
func (c *cancelAtBezierErrContext) Value(any) any { return nil }
func (c *cancelAtBezierErrContext) Err() error {
	c.calls++
	if c.calls >= c.cancelAt { return context.Canceled }
	return nil
}
