package font

import (
	"encoding/binary"
	"testing"
)

func TestTrueTypeCMapFormat4MapsBMPCharacters(t *testing.T) {
	data:=make([]byte,32)
	binary.BigEndian.PutUint16(data[0:2],4)
	binary.BigEndian.PutUint16(data[2:4],32)
	binary.BigEndian.PutUint16(data[6:8],4)
	binary.BigEndian.PutUint16(data[14:16],65)
	binary.BigEndian.PutUint16(data[16:18],0xffff)
	binary.BigEndian.PutUint16(data[20:22],65)
	binary.BigEndian.PutUint16(data[22:24],0xffff)
	binary.BigEndian.PutUint16(data[24:26],uint16(int16(-64)))
	binary.BigEndian.PutUint16(data[26:28],1)
	cmap,err:=parseTrueTypeCMap4(data)
	if err!=nil {t.Fatal(err)}
	if gid,ok:=cmap.GlyphID('A');!ok||gid!=1 {t.Fatalf("GID('A')=%d,%v; want 1,true",gid,ok)}
	if _,ok:=cmap.GlyphID('B');ok {t.Fatal("unexpected mapping for B")}
}

func TestTrueTypeCMapFormat12MapsSupplementaryCharacters(t *testing.T) {
	data:=make([]byte,28)
	binary.BigEndian.PutUint16(data[0:2],12)
	binary.BigEndian.PutUint32(data[4:8],28)
	binary.BigEndian.PutUint32(data[12:16],1)
	binary.BigEndian.PutUint32(data[16:20],0x1f600)
	binary.BigEndian.PutUint32(data[20:24],0x1f601)
	binary.BigEndian.PutUint32(data[24:28],7)
	cmap,err:=parseTrueTypeCMap12(data)
	if err!=nil {t.Fatal(err)}
	if gid,ok:=cmap.GlyphID(0x1f601);!ok||gid!=8 {t.Fatalf("supplementary GID=%d,%v; want 8,true",gid,ok)}
}

func TestTrueTypeCMapRejectsMalformedSegmentsAndGroups(t *testing.T) {
	format4:=make([]byte,32)
	binary.BigEndian.PutUint16(format4[0:2],4)
	binary.BigEndian.PutUint16(format4[2:4],32)
	binary.BigEndian.PutUint16(format4[6:8],4)
	binary.BigEndian.PutUint16(format4[14:16],10)
	binary.BigEndian.PutUint16(format4[16:18],9)
	if _,err:=parseTrueTypeCMap4(format4);err==nil {t.Fatal("expected descending segment rejection")}
	format12:=make([]byte,28)
	binary.BigEndian.PutUint16(format12[0:2],12)
	binary.BigEndian.PutUint32(format12[4:8],28)
	binary.BigEndian.PutUint32(format12[12:16],1)
	binary.BigEndian.PutUint32(format12[16:20],20)
	binary.BigEndian.PutUint32(format12[20:24],10)
	if _,err:=parseTrueTypeCMap12(format12);err==nil {t.Fatal("expected inverted group rejection")}
}


func TestTrueTypeCMapFormat4RejectsOverlappingSegments(t *testing.T) {
	data:=make([]byte,40)
	binary.BigEndian.PutUint16(data[0:2],4)
	binary.BigEndian.PutUint16(data[2:4],40)
	binary.BigEndian.PutUint16(data[6:8],6)
	binary.BigEndian.PutUint16(data[14:16],70)
	binary.BigEndian.PutUint16(data[16:18],80)
	binary.BigEndian.PutUint16(data[18:20],0xffff)
	binary.BigEndian.PutUint16(data[22:24],65)
	binary.BigEndian.PutUint16(data[24:26],70)
	binary.BigEndian.PutUint16(data[26:28],0xffff)
	if _,err:=parseTrueTypeCMap4(data);err==nil {t.Fatal("expected overlapping format 4 segments rejection")}
}
