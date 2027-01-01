package display

import (
	"errors"
	"math"
	"math/rand"
	"reflect"
	"testing"

	"github.com/jilieryuyi/go-pdf/geometry"
)

func spatialCommand(x0,y0,x1,y1 float64) Command {
	return Command{Bounds:geometry.Rect{Min:geometry.Point{X:x0,Y:y0},Max:geometry.Point{X:x1,Y:y1}}}
}

func TestSpatialIndexQueryMatchesBruteForce(t *testing.T) {
	list:=&List{Commands:[]Command{spatialCommand(0,0,10,10),spatialCommand(20,20,30,30),spatialCommand(10,2,15,8),spatialCommand(-5,-5,-1,-1),spatialCommand(8,8,12,12)}}
	index,err:=NewSpatialIndex(list,0); if err!=nil { t.Fatal(err) }
	query:=geometry.Rect{Min:geometry.Point{X:10,Y:5},Max:geometry.Point{X:11,Y:9}}
	got,err:=index.Query(query); if err!=nil { t.Fatal(err) }
	want:=[]int{0,2,4}; if !reflect.DeepEqual(got,want) { t.Fatalf("Query()=%v, want %v",got,want) }
}

func TestSpatialIndexEmptyAndEdgeIntersection(t *testing.T) {
	empty,err:=NewSpatialIndex(nil,1); if err!=nil { t.Fatal(err) }
	got,err:=empty.Query(geometry.Rect{}); if err!=nil || len(got)!=0 { t.Fatalf("empty query=%v, err=%v",got,err) }
	index,err:=NewSpatialIndex(&List{Commands:[]Command{spatialCommand(0,0,1,1)}},1); if err!=nil { t.Fatal(err) }
	got,err=index.Query(geometry.Rect{Min:geometry.Point{X:1,Y:1},Max:geometry.Point{X:2,Y:2}})
	if err!=nil || !reflect.DeepEqual(got,[]int{0}) { t.Fatalf("edge query=%v, err=%v",got,err) }
}

func TestSpatialIndexRejectsInvalidBoundsAndQueries(t *testing.T) {
	for _,bounds:=range []geometry.Rect{
		{Min:geometry.Point{X:math.NaN()},Max:geometry.Point{X:1,Y:1}},
		{Min:geometry.Point{X:2,Y:0},Max:geometry.Point{X:1,Y:1}},
		{Min:geometry.Point{X:0,Y:0},Max:geometry.Point{X:math.Inf(1),Y:1}},
	} {
		if _,err:=NewSpatialIndex(&List{Commands:[]Command{{Bounds:bounds}}},0); err==nil { t.Fatalf("accepted invalid bounds: %#v",bounds) }
	}
	index,err:=NewSpatialIndex(&List{Commands:[]Command{spatialCommand(0,0,1,1)}},0); if err!=nil { t.Fatal(err) }
	if _,err=index.Query(geometry.Rect{Min:geometry.Point{X:math.NaN()},Max:geometry.Point{X:1,Y:1}}); err==nil { t.Fatal("accepted non-finite query") }
}

func TestSpatialIndexEnforcesNodeBudget(t *testing.T) {
	list:=&List{Commands:[]Command{spatialCommand(0,0,1,1),spatialCommand(2,2,3,3)}}
	if _,err:=NewSpatialIndex(list,2); !errors.Is(err,ErrSpatialIndexResourceLimit) { t.Fatalf("node budget error=%v",err) }
	if _,err:=NewSpatialIndex(list,3); err!=nil { t.Fatalf("exact node budget rejected: %v",err) }
}

func TestSpatialIndexRandomizedQueriesMatchBruteForce(t *testing.T) {
	rng:=rand.New(rand.NewSource(42))
	list:=&List{Commands:make([]Command,300)}
	for i:=range list.Commands {
		x,y:=rng.Float64()*200-100,rng.Float64()*200-100
		w,h:=rng.Float64()*12,rng.Float64()*12
		list.Commands[i]=spatialCommand(x,y,x+w,y+h)
	}
	index,err:=NewSpatialIndex(list,0)
	if err!=nil { t.Fatal(err) }
	for q:=0;q<150;q++ {
		x,y:=rng.Float64()*220-110,rng.Float64()*220-110
		w,h:=rng.Float64()*30,rng.Float64()*30
		rect:=geometry.Rect{Min:geometry.Point{X:x,Y:y},Max:geometry.Point{X:x+w,Y:y+h}}
		got,err:=index.Query(rect)
		if err!=nil { t.Fatal(err) }
		want:=make([]int,0)
		for i,command:=range list.Commands {
			if spatialRectsIntersect(command.Bounds,rect) { want=append(want,i) }
		}
		if !reflect.DeepEqual(got,want) { t.Fatalf("query %d: got %v, want %v",q,got,want) }
	}
}

func TestSpatialIndexQueryTransformedViewport(t *testing.T) {
	list:=&List{Commands:[]Command{
		spatialCommand(0,0,10,10),
		spatialCommand(20,20,30,30),
		spatialCommand(-5,2,-1,8),
	}}
	index,err:=NewSpatialIndex(list,0)
	if err!=nil { t.Fatal(err) }

	// A 90-degree rotation followed by translation maps the target viewport
	// back to a conservative user-space rectangle.
	transform:=geometry.Matrix{A:0,B:1,C:-1,D:0,E:100,F:0}
	viewport:=geometry.Rect{
		Min:geometry.Point{X:89,Y:1},
		Max:geometry.Point{X:98,Y:8},
	}
	got,err:=index.QueryTransformed(viewport,transform)
	if err!=nil { t.Fatal(err) }
	want:=[]int{0}
	if !reflect.DeepEqual(got,want) { t.Fatalf("transformed query=%v, want %v",got,want) }
}

func TestSpatialIndexQueryTransformedRejectsInvalidTransform(t *testing.T) {
	index,err:=NewSpatialIndex(&List{Commands:[]Command{spatialCommand(0,0,1,1)}},0)
	if err!=nil { t.Fatal(err) }
	viewport:=geometry.Rect{Min:geometry.Point{},Max:geometry.Point{X:1,Y:1}}
	if _,err:=index.QueryTransformed(viewport,geometry.Matrix{});err==nil {
		t.Fatal("accepted singular transform")
	}
	if _,err:=index.QueryTransformed(geometry.Rect{Min:geometry.Point{X:math.NaN()},Max:geometry.Point{X:1,Y:1}},geometry.Identity());err==nil {
		t.Fatal("accepted invalid viewport")
	}
}

func TestSpatialIndexQueryWithLimit(t *testing.T) {
	list:=&List{Commands:[]Command{
		spatialCommand(0,0,2,2),
		spatialCommand(1,1,3,3),
		spatialCommand(2,2,4,4),
		spatialCommand(20,20,30,30),
	}}
	index,err:=NewSpatialIndex(list,0)
	if err!=nil { t.Fatal(err) }
	query:=geometry.Rect{Min:geometry.Point{X:0,Y:0},Max:geometry.Point{X:5,Y:5}}
	got,err:=index.QueryWithLimit(query,3)
	if err!=nil || !reflect.DeepEqual(got,[]int{0,1,2}) {
		t.Fatalf("bounded query=%v, err=%v",got,err)
	}
	if got,err=index.QueryWithLimit(query,2); !errors.Is(err,ErrSpatialQueryLimit) || got!=nil {
		t.Fatalf("overflow query=%v, err=%v; want nil result and ErrSpatialQueryLimit",got,err)
	}
	if _,err=index.QueryWithLimit(query,0);err==nil {
		t.Fatal("zero result limit accepted")
	}
}

func TestSpatialIndexTransformedQueryWithLimit(t *testing.T) {
	list:=&List{Commands:[]Command{
		spatialCommand(0,0,10,10),
		spatialCommand(1,1,9,9),
		spatialCommand(20,20,30,30),
	}}
	index,err:=NewSpatialIndex(list,0)
	if err!=nil { t.Fatal(err) }
	viewport:=geometry.Rect{Min:geometry.Point{X:0,Y:0},Max:geometry.Point{X:10,Y:10}}
	got,err:=index.QueryTransformedWithLimit(viewport,geometry.Identity(),2)
	if err!=nil || !reflect.DeepEqual(got,[]int{0,1}) {
		t.Fatalf("transformed bounded query=%v, err=%v",got,err)
	}
	if got,err=index.QueryTransformedWithLimit(viewport,geometry.Identity(),1); !errors.Is(err,ErrSpatialQueryLimit) || got!=nil {
		t.Fatalf("transformed overflow query=%v, err=%v",got,err)
	}
}
