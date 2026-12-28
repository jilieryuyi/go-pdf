package pdf

import (
	"github.com/jilieryuyi/go-pdf/display"
	"github.com/jilieryuyi/go-pdf/geometry"
	"github.com/jilieryuyi/go-pdf/internal/font"
)

// buildPageFormTextDisplayList emits text from page-invoked Form XObjects.
// Each Form's glyph commands receive a hierarchical paint key rooted at the
// page Do offset, so they sort between surrounding page commands and alongside
// the Form's path/image descendants.
func (d *Document) buildPageFormTextDisplayList(pageIndex int, opts PageTextOptions, expansion font.TrueTypeGlyphExpansionOptions, maxSegments int, pageTransform geometry.Matrix) (*display.List, error) {
	invocations, err := d.TracePageImageXObjectInvocations(pageIndex, opts.Content)
	if err != nil {
		return nil, err
	}
	out := &display.List{}
	for _, invocation := range invocations {
		form, parseErr := d.ParsePageFormXObject(pageIndex, invocation.ResourceName, opts.Content)
		if parseErr != nil {
			// Image XObjects share the page's Do invocation stream. They are
			// handled by the image builders and are not Form text sources.
			if IsCode(parseErr, ErrUnsupported) {
				continue
			}
			return nil, parseErr
		}
		commands, buildErr := d.BuildFormTextDisplayList(form, invocation.CTM, opts, expansion, maxSegments)
		if buildErr != nil {
			return nil, buildErr
		}
		for i := range commands.Commands {
			command := commands.Commands[i]
			command.ContentOffset = invocation.Offset
			command.PaintOrder = appendPaintOrder([]int{invocation.Offset}, commands.Commands[i].ContentOffset)
			command.Transform = pageTransform
			command.PreserveActiveClips = true
			out.Append(command)
		}
	}
	return out, nil
}
