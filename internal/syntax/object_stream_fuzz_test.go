package syntax

import "testing"

// FuzzParseObjectStreamDecoded exercises attacker-controlled object-stream
// headers and member ranges under deliberately small parsing budgets.
func FuzzParseObjectStreamDecoded(f *testing.F) {
	f.Add([]byte("5 0 42"), uint8(1), uint8(4), uint8(0))
	f.Add([]byte("5 0 6 3 42 [1 2]"), uint8(2), uint8(8), uint8(1))
	f.Add([]byte("1 0"), uint8(255), uint8(0), uint8(0))
	f.Add([]byte{}, uint8(1), uint8(0), uint8(0))

	f.Fuzz(func(t *testing.T, data []byte, nSeed, firstSeed, indexSeed uint8) {
		const maxInput = 64 << 10
		if len(data) > maxInput {
			t.Skip()
		}

		n := uint64(nSeed%16) + 1
		first := uint64(firstSeed)
		if len(data) == 0 {
			first = 0
		} else {
			first %= uint64(len(data) + 1)
		}
		index := uint32(indexSeed) % uint32(n)

		stream := Stream{
			Dictionary: Dictionary{
				"Type":  Name("ObjStm"),
				"N":     Number(n),
				"First": Number(first),
			},
			Data: data,
		}
		_, _ = parseObjectStreamDecoded(stream, data, 1, index, ObjectStreamOptions{
			MaxObjects:      16,
			MaxDecodedBytes: maxInput,
		})
	})
}
