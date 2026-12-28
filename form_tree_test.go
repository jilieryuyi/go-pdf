package pdf
import ("bytes"; "context"; "testing")
func TestTracePageXObjectTreeExpandsFormLocalResources(t *testing.T) {
 data := formXObjectPDFForTest("<< /Type /XObject /Subtype /Form /BBox [0 0 1 1] /Resources << /XObject << /Inner 6 0 R >> >>", []byte("/Inner Do"))
 doc, err := OpenPDF(bytes.NewReader(data), int64(len(data)), OpenOptions{}); if err != nil { t.Fatal(err) }; defer doc.Close()
 got, err := doc.TracePageXObjectTree(context.Background(), 0, ContentParseOptions{}, 8, 16); if err != nil { t.Fatal(err) }
 if len(got) != 2 { t.Fatalf("tree invocation count = %d, want 2: %+v", len(got), got) }
 if got[0].ResourceName != "Fm1" || got[0].Subtype != "Form" || got[0].Depth != 1 { t.Fatalf("root invocation = %+v", got[0]) }
 if got[1].ResourceName != "Inner" || got[1].Subtype != "Image" || got[1].Depth != 2 { t.Fatalf("nested invocation = %+v", got[1]) }
}