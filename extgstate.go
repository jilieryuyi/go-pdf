package pdf

import (
	"fmt"
	"math"

	"github.com/jilieryuyi/go-pdf/internal/syntax"
)

// ExtGStateAttributes is the supported, resolved subset of a PDF ExtGState.
// BlendModes preserves the PDF name or ordered fallback array. Soft masks and
// transfer functions are rejected when they require unsupported interpretation.
// validatePDFDashArray enforces finite, non-negative PDF dash entries and
// a representable effective period. Odd-length arrays are logically repeated
// once by PDF so dash/gap parity remains alternating.
func validatePDFDashArray(pattern []float64) error {
	var period float64
	for _, length := range pattern {
		if !finite(length) || length < 0 {
			return fmt.Errorf("dash array entries must be finite non-negative numbers")
		}
		period += length
		if math.IsInf(period, 0) {
			return fmt.Errorf("dash array period overflows")
		}
	}
	if len(pattern) == 0 {
		return nil
	}
	if len(pattern)%2 != 0 {
		period *= 2
		if math.IsInf(period, 0) {
			return fmt.Errorf("repeated dash array period overflows")
		}
	}
	if period <= 0 {
		return fmt.Errorf("non-empty dash array must contain a positive value")
	}
	return nil
}

type ExtGStateAttributes struct {
	LineWidth float64
	LineCap int
	LineJoin int
	MiterLimit float64
	DashPattern []float64
	DashPhase float64
	StrokeAlpha float64
	FillAlpha float64
	BlendModes []string
	OverprintStroke bool
	OverprintFill bool
	OverprintMode int
	AlphaIsShape bool
	TextKnockout bool
	// Present identifies entries explicitly supplied by the resource; absent entries preserve current state.
	Present map[string]bool
	RenderingIntent string
	Flatness float64
	StrokeAdjustment bool
}

// PageExtGState resolves a named ExtGState resource for a page. Returned slices
// are owned by the caller. Unsupported complex entries fail explicitly.
func (d *Document) PageExtGState(pageIndex int, name string) (ExtGStateAttributes, error) {
	if d == nil {
		return ExtGStateAttributes{}, nilDocumentError("graphics", "PageExtGState")
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed { return ExtGStateAttributes{}, &Error{Code: ErrClosed, Stage: "graphics", Op: "PageExtGState", Offset: -1, Object: -1, Page: pageIndex} }
	if d.pdfState == nil { return ExtGStateAttributes{}, wrapError(ErrInvalidInput, "graphics", "PageExtGState", fmt.Errorf("document was opened without OpenPDF")) }
	if pageIndex < 0 || pageIndex >= len(d.pdfState.pageResources) { return ExtGStateAttributes{}, wrapError(ErrInvalidInput, "graphics", "PageExtGState", fmt.Errorf("page index %d out of range", pageIndex)) }
	resources := d.pdfState.pageResources[pageIndex]
	raw, ok := resources["ExtGState"]
	if !ok { return ExtGStateAttributes{}, wrapError(ErrInvalidInput, "graphics", "PageExtGState", fmt.Errorf("page has no ExtGState resources")) }
	value, err := resolvePDFValue(d.pdfState.objects, raw)
	if err != nil { return ExtGStateAttributes{}, wrapError(ErrMalformedPDF, "graphics", "PageExtGState", err) }
	dict, ok := value.(syntax.Dictionary)
	if !ok { return ExtGStateAttributes{}, wrapError(ErrMalformedPDF, "graphics", "PageExtGState", fmt.Errorf("ExtGState resource category is %T, not a dictionary", value)) }
	raw, ok = dict[name]
	if !ok { return ExtGStateAttributes{}, wrapError(ErrInvalidInput, "graphics", "PageExtGState", fmt.Errorf("ExtGState resource /%s not found", name)) }
	value, err = resolvePDFValue(d.pdfState.objects, raw)
	if err != nil { return ExtGStateAttributes{}, wrapError(ErrMalformedPDF, "graphics", "PageExtGState", err) }
	ext, ok := value.(syntax.Dictionary)
	if !ok { return ExtGStateAttributes{}, wrapError(ErrMalformedPDF, "graphics", "PageExtGState", fmt.Errorf("ExtGState /%s is %T, not a dictionary", name, value)) }
	attrs, err := parseExtGState(ext, d.pdfState.objects)
	if err != nil { return ExtGStateAttributes{}, wrapError(ErrMalformedPDF, "graphics", "PageExtGState", fmt.Errorf("ExtGState /%s: %w", name, err)) }
	return attrs, nil
}

func parseExtGState(dict syntax.Dictionary, objects *syntax.ObjectResolver) (ExtGStateAttributes, error) {
	a := ExtGStateAttributes{Present: make(map[string]bool), LineWidth:1, MiterLimit:10, StrokeAlpha:1, FillAlpha:1, BlendModes:[]string{"Normal"}, TextKnockout:true, RenderingIntent:"RelativeColorimetric", Flatness:1}
	resolve := func(v syntax.Object) (syntax.Object,error) { return resolvePDFValue(objects,v) }
	number := func(key string, dst *float64, min,max float64) error {
		raw,ok:=dict[key]; if !ok{return nil}; a.Present[key]=true; v,err:=resolve(raw); if err!=nil{return err}
		n,ok:=v.(syntax.Number); if !ok || !finite(float64(n)) || float64(n)<min || float64(n)>max{return fmt.Errorf("/%s must be a finite number in [%g,%g]",key,min,max)}
		*dst=float64(n); return nil
	}
	integer := func(key string,dst *int,min,max int) error {
		var n float64; if err:=number(key,&n,float64(min),float64(max));err!=nil{return err}
		if _,ok:=dict[key];ok {if math.Trunc(n)!=n{return fmt.Errorf("/%s must be an integer",key)};*dst=int(n)};return nil
	}
	boolean := func(key string,dst *bool) error {
		raw,ok:=dict[key];if !ok{return nil};a.Present[key]=true;v,err:=resolve(raw);if err!=nil{return err};b,ok:=v.(syntax.Boolean);if !ok{return fmt.Errorf("/%s must be boolean",key)};*dst=bool(b);return nil
	}
	if err:=number("LW",&a.LineWidth,0,math.MaxFloat64);err!=nil{return a,err}
	if err:=integer("LC",&a.LineCap,0,2);err!=nil{return a,err}
	if err:=integer("LJ",&a.LineJoin,0,2);err!=nil{return a,err}
	if err:=number("ML",&a.MiterLimit,1,math.MaxFloat64);err!=nil{return a,err}
	if err:=number("CA",&a.StrokeAlpha,0,1);err!=nil{return a,err}
	if err:=number("ca",&a.FillAlpha,0,1);err!=nil{return a,err}
	if err:=number("FL",&a.Flatness,0,100);err!=nil{return a,err}
	if err:=integer("OPM",&a.OverprintMode,0,1);err!=nil{return a,err}
	if err:=boolean("OP",&a.OverprintStroke);err!=nil{return a,err}
	a.OverprintFill=a.OverprintStroke
	if raw,ok:=dict["op"];ok {a.Present["op"]=true;v,err:=resolve(raw);if err!=nil{return a,err};b,ok:=v.(syntax.Boolean);if !ok{return a,fmt.Errorf("/op must be boolean")};a.OverprintFill=bool(b)}
	if err:=boolean("AIS",&a.AlphaIsShape);err!=nil{return a,err}
	if err:=boolean("TK",&a.TextKnockout);err!=nil{return a,err}
	if err:=boolean("SA",&a.StrokeAdjustment);err!=nil{return a,err}
	if raw,ok:=dict["RI"];ok {a.Present["RI"]=true;v,err:=resolve(raw);if err!=nil{return a,err};n,ok:=v.(syntax.Name);if !ok{return a,fmt.Errorf("/RI must be a name")};a.RenderingIntent=string(n);switch a.RenderingIntent{case "AbsoluteColorimetric","RelativeColorimetric","Saturation","Perceptual":default:return a,fmt.Errorf("unsupported rendering intent /%s",a.RenderingIntent)}}
	if raw,ok:=dict["D"];ok {
		a.Present["D"]=true
		v,err:=resolve(raw);if err!=nil{return a,err};pair,ok:=v.(syntax.Array);if !ok||len(pair)!=2{return a,fmt.Errorf("/D must be a two-element array")}
		patternValue,err:=resolve(pair[0]);if err!=nil{return a,err};pattern,ok:=patternValue.(syntax.Array);if !ok{return a,fmt.Errorf("/D dash pattern must be an array")}
		for _,item:=range pattern {resolved,err:=resolve(item);if err!=nil{return a,err};n,ok:=resolved.(syntax.Number);if !ok||!finite(float64(n))||n<0{return a,fmt.Errorf("/D dash entries must be finite non-negative numbers")};a.DashPattern=append(a.DashPattern,float64(n))}
		if err := validatePDFDashArray(a.DashPattern); err != nil {
			return a, fmt.Errorf("/D: %w", err)
		}
		phase,ok:=pair[1].(syntax.Number);if !ok||!finite(float64(phase))||phase<0{return a,fmt.Errorf("/D phase must be finite and non-negative")};a.DashPhase=float64(phase)
	}
	if raw,ok:=dict["BM"];ok {
		a.Present["BM"]=true
		v,err:=resolve(raw);if err!=nil{return a,err}
		switch x:=v.(type){case syntax.Name:a.BlendModes=[]string{string(x)};case syntax.Array:a.BlendModes=nil;for _,item:=range x{resolved,err:=resolve(item);if err!=nil{return a,err};n,ok:=resolved.(syntax.Name);if !ok{return a,fmt.Errorf("/BM array entries must be names")};a.BlendModes=append(a.BlendModes,string(n))};if len(a.BlendModes)==0{return a,fmt.Errorf("/BM array cannot be empty")};default:return a,fmt.Errorf("/BM must be a name or array of names")}
		for _,mode:=range a.BlendModes{switch mode{case "Normal","Multiply","Screen","Overlay","Darken","Lighten","ColorDodge","ColorBurn","HardLight","SoftLight","Difference","Exclusion","Hue","Saturation","Color","Luminosity":default:return a,fmt.Errorf("unsupported blend mode /%s",mode)}}
	}
	if raw,ok:=dict["SMask"];ok {v,err:=resolve(raw);if err!=nil{return a,err};n,ok:=v.(syntax.Name);if !ok||string(n)!="None"{return a,fmt.Errorf("soft-mask dictionaries are not yet supported")}}
	for _,key:=range []string{"TR","TR2"} {if raw,ok:=dict[key];ok {v,err:=resolve(raw);if err!=nil{return a,err};if n,ok:=v.(syntax.Name);!ok||string(n)!="Identity"&&string(n)!="Default"{return a,fmt.Errorf("transfer function /%s is not supported",key)}}}
	return a,nil
}
