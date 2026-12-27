package display

import "fmt"

// RGBAColor is a straight-alpha (unassociated) 8-bit sRGB-like color value.
// Its channel values are interpreted as encoded output components; this
// primitive does not perform color-space conversion or color management.
type RGBAColor struct {
	R, G, B, A uint8
}

// CompositeFillMaskRGBA applies a solid color through an 8-bit coverage mask
// to a tightly packed, straight-alpha RGBA destination using Porter-Duff
// source-over compositing. mask contains one coverage byte per pixel and dst
// contains exactly four bytes per pixel in R,G,B,A order.
//
// The mask and destination must not overlap in memory. The destination is
// modified in place. A zero-coverage pixel is left byte-for-byte unchanged.
// This primitive does not perform color-space conversion, blend modes,
// overprint, or soft-mask evaluation.
func CompositeFillMaskRGBA(dst, mask []byte, source RGBAColor) error {
	maxInt := int(^uint(0) >> 1)
	if len(mask) > maxInt/4 {
		return fmt.Errorf("RGBA destination size overflows int")
	}
	want := len(mask) * 4
	if len(dst) != want {
		return fmt.Errorf("RGBA destination length %d does not match mask pixel count %d (want %d bytes)", len(dst), len(mask), want)
	}

	for i, coverage := range mask {
		if coverage == 0 || source.A == 0 {
			continue
		}
		sa := (uint32(source.A)*uint32(coverage) + 127) / 255
		if sa == 0 {
			continue
		}
		offset := i * 4
		da := uint32(dst[offset+3])
		inverseSourceAlpha := uint32(255) - sa
		// Keep alpha in a common 0..65025 numerator domain. Dividing
		// color numerators by this value produces straight-alpha channels.
		outAlphaNumerator := sa*255 + da*inverseSourceAlpha
		outAlpha := (outAlphaNumerator + 127) / 255
		for channel, sourceComponent := range [...]uint8{source.R, source.G, source.B} {
			destinationComponent := uint32(dst[offset+channel])
			numerator := uint32(sourceComponent)*sa*255 +
				destinationComponent*da*inverseSourceAlpha
			dst[offset+channel] = uint8((numerator + outAlphaNumerator/2) / outAlphaNumerator)
		}
		dst[offset+3] = uint8(outAlpha)
	}
	return nil
}
