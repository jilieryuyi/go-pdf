package content

import (
	"context"
	"fmt"
	"io"
)

// lzwReader decodes PDF's MSB-first LZW stream. Its dictionary stores prefix
// links and suffix bytes rather than allocating one slice per dictionary entry.
// Only the current phrase is materialized, in a fixed 4096-byte scratch buffer.
type lzwReader struct {
	ctx         context.Context
	data        []byte
	bitOffset   int
	earlyChange int
	codeWidth   int
	nextCode    int
	prefix      [4096]uint16
	suffix      [4096]byte
	previous    int
	phrase      [4096]byte
	phraseLen   int
	phrasePos   int
	ended       bool
	sawClear    bool
}

func newLZWReader(ctx context.Context, data []byte, earlyChange int) (*lzwReader, error) {
	if earlyChange != 0 && earlyChange != 1 {
		return nil, fmt.Errorf("LZW EarlyChange must be 0 or 1, got %d", earlyChange)
	}
	if ctx == nil {
		return nil, fmt.Errorf("nil LZW context")
	}
	return &lzwReader{
		ctx:         ctx,
		data:        data,
		earlyChange: earlyChange,
		codeWidth:   9,
		nextCode:    258,
		previous:    -1,
	}, nil
}

func (r *lzwReader) readCode() (int, error) {
	remaining := len(r.data)*8 - r.bitOffset
	if remaining < r.codeWidth {
		if remaining == 0 {
			return 0, io.EOF
		}
		return 0, io.ErrUnexpectedEOF
	}
	code := 0
	for i := 0; i < r.codeWidth; i++ {
		position := r.bitOffset + i
		bit := (r.data[position/8] >> (7 - uint(position%8))) & 1
		code = (code << 1) | int(bit)
	}
	r.bitOffset += r.codeWidth
	return code, nil
}

func (r *lzwReader) resetTable() {
	r.codeWidth = 9
	r.nextCode = 258
	r.previous = -1
}

func (r *lzwReader) expand(code int) (int, error) {
	length := 0
	for code >= 258 {
		if code >= r.nextCode || code >= len(r.prefix) || length >= len(r.phrase)-1 {
			return 0, fmt.Errorf("invalid or cyclic LZW dictionary code")
		}
		r.phrase[length] = r.suffix[code]
		length++
		code = int(r.prefix[code])
	}
	if code < 0 || code > 255 || length >= len(r.phrase) {
		return 0, fmt.Errorf("invalid LZW literal or dictionary chain")
	}
	r.phrase[length] = byte(code)
	length++
	for left, right := 0, length-1; left < right; left, right = left+1, right-1 {
		r.phrase[left], r.phrase[right] = r.phrase[right], r.phrase[left]
	}
	return length, nil
}

func (r *lzwReader) nextPhrase() error {
	for {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		code, err := r.readCode()
		if err != nil {
			if err == io.EOF {
				return fmt.Errorf("LZW stream is missing EOD code")
			}
			return fmt.Errorf("truncated LZW code: %w", err)
		}

		switch code {
		case 256: // Clear table.
			r.sawClear = true
			r.resetTable()
			continue
		case 257: // End of data.
			if !r.sawClear {
				return fmt.Errorf("LZW stream must begin with clear-table code")
			}
			r.ended = true
			return io.EOF
		}

		if !r.sawClear {
			return fmt.Errorf("LZW stream must begin with clear-table code")
		}

		if r.previous < 0 {
			if code > 255 {
				return fmt.Errorf("first LZW code after clear must be a literal, got %d", code)
			}
			r.phrase[0] = byte(code)
			r.phraseLen = 1
			r.phrasePos = 0
			r.previous = code
			return nil
		}

		var length int
		if code < r.nextCode {
			length, err = r.expand(code)
			if err != nil {
				return err
			}
		} else if code == r.nextCode && r.nextCode < 4096 {
			length, err = r.expand(r.previous)
			if err != nil {
				return err
			}
			if length >= len(r.phrase) {
				return fmt.Errorf("LZW phrase exceeds dictionary limit")
			}
			r.phrase[length] = r.phrase[0]
			length++
		} else {
			return fmt.Errorf("LZW code %d exceeds next dictionary code %d", code, r.nextCode)
		}

		first := r.phrase[0]
		if r.nextCode < 4096 {
			r.prefix[r.nextCode] = uint16(r.previous)
			r.suffix[r.nextCode] = first
			r.nextCode++
			if r.codeWidth < 12 && r.nextCode == (1<<r.codeWidth)-r.earlyChange {
				r.codeWidth++
			}
		}
		r.previous = code
		r.phraseLen = length
		r.phrasePos = 0
		return nil
	}
}

func (r *lzwReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.ended {
		return 0, io.EOF
	}
	written := 0
	for written < len(p) {
		if r.phrasePos >= r.phraseLen {
			if err := r.nextPhrase(); err != nil {
				if err == io.EOF && written > 0 {
					return written, nil
				}
				return written, err
			}
		}
		n := copy(p[written:], r.phrase[r.phrasePos:r.phraseLen])
		written += n
		r.phrasePos += n
	}
	return written, nil
}
