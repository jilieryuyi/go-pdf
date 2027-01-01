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
	binary.BigEndian.PutUint16(data[24:26],0xffc0)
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


func TestTrueTypeCMapFormat4MapsGlyphArrayAndValidatesOffsets(t *testing.T) {
	data := make([]byte, 34)
	binary.BigEndian.PutUint16(data[0:2], 4)
	binary.BigEndian.PutUint16(data[2:4], uint16(len(data)))
	binary.BigEndian.PutUint16(data[6:8], 4)
	binary.BigEndian.PutUint16(data[14:16], 65)
	binary.BigEndian.PutUint16(data[16:18], 0xffff)
	binary.BigEndian.PutUint16(data[20:22], 65)
	binary.BigEndian.PutUint16(data[22:24], 0xffff)
	binary.BigEndian.PutUint16(data[24:26], 1)
	binary.BigEndian.PutUint16(data[26:28], 1)
	binary.BigEndian.PutUint16(data[28:30], 4) // relative to this idRangeOffset word
	binary.BigEndian.PutUint16(data[32:34], 5)
	cmap, err := parseTrueTypeCMap4(data)
	if err != nil { t.Fatal(err) }
	if gid, ok := cmap.GlyphID('A'); !ok || gid != 6 {
		t.Fatalf("GID('A') = %d,%v; want 6,true", gid, ok)
	}

	oddOffset := append([]byte(nil), data...)
	binary.BigEndian.PutUint16(oddOffset[28:30], 5)
	if _, err := parseTrueTypeCMap4(oddOffset); err == nil {
		t.Fatal("expected odd idRangeOffset rejection")
	}
}

func TestTrueTypeCMapFormat4RequiresCanonicalSentinel(t *testing.T) {
	data := make([]byte, 32)
	binary.BigEndian.PutUint16(data[0:2], 4)
	binary.BigEndian.PutUint16(data[2:4], 32)
	binary.BigEndian.PutUint16(data[6:8], 4)
	binary.BigEndian.PutUint16(data[14:16], 0xffff)
	binary.BigEndian.PutUint16(data[16:18], 0xffff)
	binary.BigEndian.PutUint16(data[20:22], 0xfffe) // invalid sentinel start
	binary.BigEndian.PutUint16(data[22:24], 0xffff)
	binary.BigEndian.PutUint16(data[24:26], 1)
	binary.BigEndian.PutUint16(data[26:28], 1)
	if _, err := parseTrueTypeCMap4(data); err == nil {
		t.Fatal("expected non-canonical sentinel rejection")
	}
}

func TestTrueTypeCMapFormat12ValidatesReservedAndUnicodeRanges(t *testing.T) {
	makeFormat12 := func(start, end uint32) []byte {
		data := make([]byte, 28)
		binary.BigEndian.PutUint16(data[0:2], 12)
		binary.BigEndian.PutUint32(data[4:8], uint32(len(data)))
		binary.BigEndian.PutUint32(data[12:16], 1)
		binary.BigEndian.PutUint32(data[16:20], start)
		binary.BigEndian.PutUint32(data[20:24], end)
		binary.BigEndian.PutUint32(data[24:28], 1)
		return data
	}
	if _, err := parseTrueTypeCMap12(makeFormat12(0xd800, 0xd800)); err == nil {
		t.Fatal("expected surrogate mapping rejection")
	}
	reserved := makeFormat12(0x10000, 0x10000)
	binary.BigEndian.PutUint16(reserved[2:4], 1)
	if _, err := parseTrueTypeCMap12(reserved); err == nil {
		t.Fatal("expected non-zero reserved field rejection")
	}
	badLength := makeFormat12(0x10000, 0x10000)
	binary.BigEndian.PutUint32(badLength[4:8], 29)
	if _, err := parseTrueTypeCMap12(badLength); err == nil {
		t.Fatal("expected inconsistent group length rejection")
	}
}
