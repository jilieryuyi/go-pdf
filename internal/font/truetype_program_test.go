package font

import "testing"

func TestParseTrueTypeFontProgramBuildsBoundedOutlineIndexes(t *testing.T) {
	data, _ := makeLocaFixture(0, []byte{0,0, 0,0, 0,0, 0,0}, 0)
	program, err := ParseTrueTypeFontProgram(data, SFNTOptions{})
	if err != nil { t.Fatal(err) }
	if program.SFNT == nil || program.Metrics == nil || program.Loca == nil {
		t.Fatalf("incomplete embedded TrueType program: %+v", program)
	}
	if program.Metrics.Head.UnitsPerEm != 1000 || program.Loca.GlyphCount() != 3 {
		t.Fatalf("unexpected parsed font metadata: unitsPerEm=%d glyphs=%d", program.Metrics.Head.UnitsPerEm, program.Loca.GlyphCount())
	}
	data[0] = 0
	if program.SFNT.Flavor() != 0x00010000 {
		t.Fatalf("mutating caller buffer changed retained SFNT flavor: %x", program.SFNT.Flavor())
	}
}

func TestParseTrueTypeFontProgramRejectsInvalidPrograms(t *testing.T) {
	if _, err := ParseTrueTypeFontProgram(nil, SFNTOptions{}); err == nil { t.Fatal("expected empty font program rejection") }
	if _, err := ParseTrueTypeFontProgram([]byte("not a font"), SFNTOptions{}); err == nil { t.Fatal("expected malformed SFNT rejection") }
	data, _ := makeLocaFixture(0, []byte{0,0, 0,0, 0,0, 0,0}, 0)
	if _, err := ParseTrueTypeFontProgram(data, SFNTOptions{MaxDirectoryBytes: 12}); err == nil { t.Fatal("expected SFNT directory budget rejection") }
}


func TestParseTrueTypeFontProgramEnforcesProgramByteBudget(t *testing.T) {
	data, _ := makeLocaFixture(0, []byte{0, 0, 0, 0, 0, 0, 0, 0}, 0)
	if _, err := ParseTrueTypeFontProgram(data, SFNTOptions{MaxFontProgramBytes: int64(len(data) - 1)}); err == nil {
		t.Fatal("expected embedded font program byte budget rejection")
	}
	program, err := ParseTrueTypeFontProgram(data, SFNTOptions{MaxFontProgramBytes: int64(len(data))})
	if err != nil {
		t.Fatalf("program exactly at byte budget should be accepted: %v", err)
	}
	if got := len(program.Bytes()); got != len(data) {
		t.Fatalf("retained program length = %d; want %d", got, len(data))
	}
}

func FuzzParseTrueTypeFontProgram(f *testing.F) {
	valid, _ := makeLocaFixture(0, []byte{0, 0, 0, 0, 0, 0, 0, 0}, 0)
	f.Add(valid)
	f.Add([]byte{})
	f.Add([]byte("not a font"))
	f.Fuzz(func(t *testing.T, data []byte) {
		program, err := ParseTrueTypeFontProgram(data, SFNTOptions{MaxFontProgramBytes: 1 << 20})
		if err == nil && program != nil {
			if program.Metrics == nil || program.Loca == nil {
				t.Fatal("successful parse returned incomplete font program indexes")
			}
			program.GlyphIDForUnicode(rune(65))
			program.Bytes()
		}
	})
}
