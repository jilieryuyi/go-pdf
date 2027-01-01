package font

import (
	"testing"
)

func TestParseCMapUnicodeAndCIDMappings(t *testing.T) {
	data := []byte(`/CMapName /Test-H def
1 begincodespacerange
<00> <ff>
endcodespacerange
2 beginbfchar
<01> <0041>
<02> <D83DDE00>
endbfchar
1 beginbfrange
<10> <12> <0061>
endbfrange
1 begincidchar
<01> 7
endcidchar
1 begincidrange
<20> <22> 100
endcidrange
`)
	c, err := ParseCMap(data, CMapOptions{})
	if err != nil { t.Fatal(err) }
	if c.Name() != "Test-H" { t.Fatalf("name = %q", c.Name()) }
	for _, tt := range []struct{ code []byte; want string }{{[]byte{1},"A"},{[]byte{2},"😀"},{[]byte{0x10},"a"},{[]byte{0x11},"b"},{[]byte{0x12},"c"}} {
		got,ok:=c.LookupUnicode(tt.code);if !ok||got!=tt.want{t.Errorf("LookupUnicode(%x) = %q,%v; want %q",tt.code,got,ok,tt.want)}
	}
	if got,ok:=c.LookupCID([]byte{1});!ok||got!=7{t.Fatalf("cidchar = %d,%v",got,ok)}
	if got,ok:=c.LookupCID([]byte{0x21});!ok||got!=101{t.Fatalf("cidrange = %d,%v",got,ok)}
	if got,n,ok:=c.ReadCode([]byte{0x11,0x22});!ok||n!=1||len(got)!=1||got[0]!=0x11{t.Fatalf("ReadCode = %x,%d,%v",got,n,ok)}
}

func TestParseCMapLongestCodespaceAndBfrangeArray(t *testing.T) {
	data:=[]byte(`2 begincodespacerange <00> <7f> <8100> <81ff> endcodespacerange
1 beginbfrange <8100> <8102> [<0041> <0042> <0043>] endbfrange`)
	c,err:=ParseCMap(data,CMapOptions{});if err!=nil{t.Fatal(err)}
	if got,n,ok:=c.ReadCode([]byte{0x81,0x01});!ok||n!=2||string(got)!=string([]byte{0x81,0x01}){t.Fatalf("two-byte code = %x,%d,%v",got,n,ok)}
	for i,want:=range []string{"A","B","C"}{got,ok:=c.LookupUnicode([]byte{0x81,byte(i)});if !ok||got!=want{t.Errorf("array mapping %d = %q,%v",i,got,ok)}}
	copySpaces:=c.CodeSpaces();copySpaces[0].Low[0]=0xff
	if c.MatchCode([]byte{0x01})!=true{t.Fatal("CodeSpaces exposed internal storage")}
}

func TestParseCMapRejectsMalformedAndOverBudgetInput(t *testing.T) {
	tests:=[][]byte{
		[]byte("1 begincodespacerange <00> <ff> endbfchar"),
		[]byte("1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <01> <D800> endbfchar"),
		[]byte("1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfrange <01> <ff> [<0041>] endbfrange"),
		[]byte("1 begincodespacerange <00> <ff> endcodespacerange 2 beginbfchar <01> <0041> endbfchar"),
		[]byte("1 begincodespacerange <0000> <ff> endcodespacerange"),
		[]byte("1 begincodespacerange <02> <01> endcodespacerange"),
	}
	for i,data:=range tests{if _,err:=ParseCMap(data,CMapOptions{});err==nil{t.Errorf("case %d: expected error",i)}}
	if _,err:=ParseCMap([]byte("1 begincodespacerange <00> <ff> endcodespacerange"),CMapOptions{MaxInputBytes:8});err==nil{t.Fatal("expected input budget error")}
	if _,err:=ParseCMap([]byte("2 begincodespacerange <00> <ff> <01> <02> endcodespacerange"),CMapOptions{MaxEntries:1});err==nil{t.Fatal("expected entry budget error")}
	if _,err:=ParseCMap([]byte("1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfrange <01> <ff> [<0041>] endbfrange"),CMapOptions{MaxArrayItems:4});err==nil{t.Fatal("expected array budget error")}
}

func TestParseCMapRejectsOverlappingRangesAndInvalidUseCMap(t *testing.T) {
	data:=[]byte(`1 begincodespacerange <00> <ff> endcodespacerange
2 beginbfrange <10> <20> <0041> <20> <30> <0051> endbfrange`)
	if _,err:=ParseCMap(data,CMapOptions{});err==nil{t.Fatal("expected overlapping ranges error")}
	if _,err:=ParseCMap([]byte("usecmap"),CMapOptions{});err==nil{t.Fatal("expected usecmap name error")}
}

func TestParseCMapMultiByteRangeCarry(t *testing.T) {
	data := []byte(`2 begincodespacerange <0100> <02ff> <ff00> <ffff> endcodespacerange
1 beginbfrange <01fe> <0201> <0041> endbfrange
1 begincidrange <fffe> <ffff> 500 endcidrange`)
	c, err := ParseCMap(data, CMapOptions{})
	if err != nil { t.Fatal(err) }
	for i, want := range []string{"A", "B", "C", "D"} {
		code := []byte{0x01, byte(0xfe+i)}
		if i >= 2 { code[0], code[1] = 0x02, byte(i-2) }
		got, ok := c.LookupUnicode(code)
		if !ok || got != want { t.Errorf("LookupUnicode(%x) = %q,%v; want %q", code, got, ok, want) }
	}
	if got, ok := c.LookupCID([]byte{0xff, 0xfe}); !ok || got != 500 { t.Fatalf("CID at fffe = %d,%v", got, ok) }
	if got, ok := c.LookupCID([]byte{0xff, 0xff}); !ok || got != 501 { t.Fatalf("CID at ffff = %d,%v", got, ok) }
}


func TestParseCMapWritingMode(t *testing.T) {
	for _, tt := range []struct {
		name       string
		program    string
		want       int
		wantErr    bool
	}{
		{name: "default horizontal", want: 0},
		{name: "explicit horizontal", program: "/WMode 0 def", want: 0},
		{name: "vertical", program: "/WMode 1 def", want: 1},
		{name: "unsupported mode", program: "/WMode 2 def", wantErr: true},
		{name: "negative mode", program: "/WMode -1 def", wantErr: true},
		{name: "fractional mode", program: "/WMode 1.5 def", wantErr: true},
		{name: "missing def", program: "/WMode 1", wantErr: true},
		{name: "duplicate mode", program: "/WMode 0 def /WMode 1 def", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte("1 begincodespacerange <00> <ff> endcodespacerange " + tt.program)
			cmap, err := ParseCMap(data, CMapOptions{})
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected malformed WMode to be rejected")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cmap.WritingMode(); got != tt.want {
				t.Fatalf("WritingMode() = %d, want %d", got, tt.want)
			}
			if got := cmap.IsVertical(); got != (tt.want == 1) {
				t.Fatalf("IsVertical() = %v, want %v", got, tt.want == 1)
			}
		})
	}
	var nilCMap *CMap
	if nilCMap.WritingMode() != 0 || nilCMap.IsVertical() {
		t.Fatal("nil CMap must report default horizontal writing mode")
	}
}

func TestParseCMapRejectsPointMappingsOverlappingRanges(t *testing.T) {
	unicodeOverlap := []byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 beginbfchar <11> <0058> endbfchar
1 beginbfrange <10> <12> <0041> endbfrange`)
	if _, err := ParseCMap(unicodeOverlap, CMapOptions{}); err == nil {
		t.Fatal("expected bfchar/bfrange source overlap to be rejected")
	}

	cidOverlap := []byte(`1 begincodespacerange <00> <ff> endcodespacerange
1 begincidchar <21> 9 endcidchar
1 begincidrange <20> <22> 100 endcidrange`)
	if _, err := ParseCMap(cidOverlap, CMapOptions{}); err == nil {
		t.Fatal("expected cidchar/cidrange source overlap to be rejected")
	}
}

func TestParseCMapAllowsPointMappingsOutsideAdjacentRanges(t *testing.T) {
	data := []byte(`1 begincodespacerange <00> <ff> endcodespacerange
2 beginbfchar <0f> <0058> <13> <0059> endbfchar
1 beginbfrange <10> <12> <0041> endbfrange
2 begincidchar <1f> 9 <23> 10 endcidchar
1 begincidrange <20> <22> 100 endcidrange`)
	if _, err := ParseCMap(data, CMapOptions{}); err != nil {
		t.Fatalf("non-overlapping point and range mappings rejected: %v", err)
	}
}
