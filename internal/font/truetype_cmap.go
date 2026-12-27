package font

import (
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf8"
)

// TrueTypeCMap is a validated Unicode-to-glyph index from an embedded
// TrueType cmap table. Format 4 and 12 subtables are supported.
const maxTrueTypeCMap12Groups = 1 << 20

type TrueTypeCMap struct {
	format4 []trueTypeCMap4Segment
	format12 []trueTypeCMap12Group
}

type trueTypeCMap4Segment struct {
	start, end uint16
	delta int16
	rangeOffset uint16
	rangeWordOffset int
	glyphs []uint16
}

type trueTypeCMap12Group struct { start, end, startGlyph uint32 }

// ParseTrueTypeCMap reads the best supported Unicode cmap subtable.
func ParseTrueTypeCMap(sfnt *SFNT) (*TrueTypeCMap, error) {
	if sfnt == nil { return nil, fmt.Errorf("TrueType cmap requires an SFNT") }
	data, err := sfnt.ReadTable("cmap", 32<<20)
	if err != nil { return nil, fmt.Errorf("read TrueType cmap: %w", err) }
	if len(data) < 4 || binary.BigEndian.Uint16(data[:2]) != 0 { return nil, fmt.Errorf("TrueType cmap header is invalid") }
	count := int(binary.BigEndian.Uint16(data[2:4]))
	if count == 0 || count > (len(data)-4)/8 { return nil, fmt.Errorf("TrueType cmap encoding records are truncated") }
	recordsEnd := 4 + count*8
	type candidate struct { offset uint32; score int }
	var candidates []candidate
	for i:=0;i<count;i++ {
		record:=data[4+i*8:12+i*8]
		platform, encoding := binary.BigEndian.Uint16(record[:2]), binary.BigEndian.Uint16(record[2:4])
		offset:=binary.BigEndian.Uint32(record[4:8])
		if uint64(offset)<uint64(recordsEnd) || uint64(offset)+2>uint64(len(data)) { continue }
		format:=binary.BigEndian.Uint16(data[offset:offset+2])
		score:=0
		if format==12 { score=1 } else if format==4 { score=1 } else { continue }
		if platform==3 && encoding==10 { score+=40 } else if platform==0 { score+=30 } else if platform==3 && encoding==1 { score+=20 }
		candidates=append(candidates,candidate{offset,score})
	}
	sort.SliceStable(candidates,func(i,j int)bool{return candidates[i].score>candidates[j].score})
	for _,candidate:=range candidates {
		offset:=int(candidate.offset)
		format:=binary.BigEndian.Uint16(data[offset:offset+2])
		switch format {
		case 12:
			if parsed,err:=parseTrueTypeCMap12(data[offset:]);err==nil{return parsed,nil}
		case 4:
			if parsed,err:=parseTrueTypeCMap4(data[offset:]);err==nil{return parsed,nil}
		}
	}
	return nil,fmt.Errorf("TrueType cmap has no valid supported Unicode format 4 or 12 subtable")
}

func parseTrueTypeCMap4(data []byte) (*TrueTypeCMap,error) {
	if len(data)<16 || binary.BigEndian.Uint16(data[:2])!=4 {return nil,fmt.Errorf("cmap format 4 header is truncated")}
	length:=int(binary.BigEndian.Uint16(data[2:4]))
	if length<16 || length>len(data) {return nil,fmt.Errorf("cmap format 4 length is invalid")}
	data=data[:length]
	segCountX2:=int(binary.BigEndian.Uint16(data[6:8]))
	if segCountX2==0 || segCountX2%2!=0 {return nil,fmt.Errorf("cmap format 4 segment count is invalid")}
	n:=segCountX2/2
	endStart:=14
	reserved:=endStart+2*n
	startStart:=reserved+2
	deltaStart:=startStart+2*n
	rangeStart:=deltaStart+2*n
	if rangeStart+2*n>len(data) || binary.BigEndian.Uint16(data[reserved:reserved+2])!=0 {return nil,fmt.Errorf("cmap format 4 arrays are truncated")}
	result:=&TrueTypeCMap{format4:make([]trueTypeCMap4Segment,n)}
	var previous uint16
	for i:=0;i<n;i++ {
		end:=binary.BigEndian.Uint16(data[endStart+2*i:])
		start:=binary.BigEndian.Uint16(data[startStart+2*i:])
		delta:=int16(binary.BigEndian.Uint16(data[deltaStart+2*i:]))
		ro:=binary.BigEndian.Uint16(data[rangeStart+2*i:])
		if start>end || (i>0 && start<=previous) {return nil,fmt.Errorf("cmap format 4 segments are invalid")}
		if ro&1 != 0 { return nil, fmt.Errorf("cmap format 4 idRangeOffset is not word-aligned") }
		result.format4[i]=trueTypeCMap4Segment{start:start,end:end,delta:delta,rangeOffset:ro,rangeWordOffset:rangeStart+2*i}
		if ro!=0 {
			first:=result.format4[i].rangeWordOffset+int(ro)
			last:=first+2*int(end-start)
			if first<rangeStart || last+2>len(data) {return nil,fmt.Errorf("cmap format 4 glyph array offset is out of range")}
			result.format4[i].glyphs=make([]uint16,int(end-start)+1)
			for j:=range result.format4[i].glyphs {result.format4[i].glyphs[j]=binary.BigEndian.Uint16(data[first+2*j:])}
		}
		previous=end
	}
	sentinel := result.format4[n-1]
	if sentinel.start != 0xffff || sentinel.end != 0xffff || sentinel.delta != 1 || sentinel.rangeOffset != 0 {return nil,fmt.Errorf("cmap format 4 sentinel segment is invalid")}
	return result,nil
}

func parseTrueTypeCMap12(data []byte) (*TrueTypeCMap,error) {
	if len(data)<16 || binary.BigEndian.Uint16(data[:2])!=12 {return nil,fmt.Errorf("cmap format 12 header is truncated")}
	length:=uint64(binary.BigEndian.Uint32(data[4:8]))
	count:=uint64(binary.BigEndian.Uint32(data[12:16]))
	if length<16 || length>uint64(len(data)) || count!=(length-16)/12 || count>maxTrueTypeCMap12Groups {return nil,fmt.Errorf("cmap format 12 length or group count is invalid")}
	if binary.BigEndian.Uint16(data[2:4]) != 0 { return nil, fmt.Errorf("cmap format 12 reserved field is non-zero") }
	result:=&TrueTypeCMap{format12:make([]trueTypeCMap12Group,int(count))}
	var previous uint32
	for i:=range result.format12 {
		offset:=16+i*12
		group:=trueTypeCMap12Group{start:binary.BigEndian.Uint32(data[offset:]),end:binary.BigEndian.Uint32(data[offset+4:]),startGlyph:binary.BigEndian.Uint32(data[offset+8:])}
		if group.start>group.end || group.end>0x10ffff || (group.start<=0xdfff && group.end>=0xd800) || (i>0 && group.start<=previous) || uint64(group.startGlyph)+uint64(group.end-group.start)>0xffffffff {return nil,fmt.Errorf("cmap format 12 group %d is invalid",i)}
		result.format12[i]=group
		previous=group.end
	}
	return result,nil
}

// GlyphID returns the glyph index for one Unicode scalar value.
func (c *TrueTypeCMap) GlyphID(codePoint rune) (uint16,bool) {
	if c==nil || codePoint<0 || codePoint>utf8.MaxRune || (codePoint>=0xd800 && codePoint<=0xdfff) {return 0,false}
	if codePoint<=0xffff && len(c.format4)>0 {
		value:=uint16(codePoint)
		i:=sort.Search(len(c.format4),func(i int)bool{return c.format4[i].end>=value})
		if i<len(c.format4) {
			s:=c.format4[i]
			if value>=s.start {
				var gid uint16
				if s.rangeOffset==0 {gid=uint16(int32(value)+int32(s.delta))} else {gid=s.glyphs[int(value-s.start)];if gid!=0 {gid=uint16(int32(gid)+int32(s.delta))}}
				if gid!=0 {return gid,true}
				return 0,false
			}
		}
	}
	if len(c.format12)>0 {
		i:=sort.Search(len(c.format12),func(i int)bool{return c.format12[i].end>=uint32(codePoint)})
		if i<len(c.format12) {g:=c.format12[i];if uint32(codePoint)>=g.start {gid:=g.startGlyph+uint32(codePoint)-g.start;if gid>0 && gid<=0xffff{return uint16(gid),true}}}
	}
	return 0,false
}
