package ipgeo

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
)

// On-disk format v1. The generator (ipgeod tool sdk) writes it; this file is the
// single reader implementation. Keep in sync with cmd/ipgeod/tool_sdk.go and
// sdk/FORMAT.md.
//
// All integers are big-endian. Every address key is stored in network byte
// order: IPv4 as 4 bytes, IPv6 as 16 bytes. Intervals are sorted and disjoint.
const (
	magic         = "IPGEOSDK"
	formatVersion = 1
	headerSize    = 128
	sectionCount  = 12

	secStrings   = 0
	secRecords   = 1
	secV4Region  = 2
	secV6Region  = 3
	secV4Country = 4
	secV4CNProv  = 5
	secSlash32   = 6
	secChinaV4   = 7
	secISPV4     = 8
	secChinaV6   = 9
	secISPV6     = 10

	// Fixed element strides (bytes). See FORMAT.md for the field layout.
	strideInterval4 = 12 // start u32 | end u32 | payload u32
	strideInterval6 = 36 // start [16] | end [16] | payload u32
	strideSlash32   = 8  // key u32 | payload u32
	strideChina4    = 8  // start u32 | end u32
	strideChina6    = 32 // start [16] | end [16]
	strideRecord    = 16 // cc u32 | province u32 | city u32 | isp u32
)

// fileHeader is the parsed form of the fixed header plus the meta blob.
type fileHeader struct {
	meta     Meta
	sections [sectionCount]sectionRef
}

type sectionRef struct {
	offset uint32
	count  uint32
}

// parseHeader reads the 128-byte header and the JSON meta blob.
func parseHeader(raw []byte) (*fileHeader, error) {
	if err := checkMagic(raw); err != nil {
		return nil, err
	}
	if got := u16(raw, 8); got != formatVersion {
		return nil, fmt.Errorf("ipgeo: unsupported format version %d (this library reads %d)", got, formatVersion)
	}
	if hs := u16(raw, 12); int(hs) != headerSize {
		return nil, fmt.Errorf("ipgeo: unexpected header size %d", hs)
	}
	bundleLen := int(u16(raw, 14))
	h := &fileHeader{}
	for i := 0; i < sectionCount; i++ {
		off := 24 + i*8
		h.sections[i] = sectionRef{offset: u32(raw, off), count: u32(raw, off+4)}
	}
	metaStart := headerSize
	metaEnd := metaStart + bundleLen
	if metaEnd > len(raw) {
		return nil, fmt.Errorf("ipgeo: truncated meta blob")
	}
	if bundleLen > 0 {
		if err := json.Unmarshal(raw[metaStart:metaEnd], &h.meta); err != nil {
			return nil, fmt.Errorf("ipgeo: decode meta: %w", err)
		}
	}
	for i, s := range h.sections {
		if s.offset == 0 && s.count == 0 {
			continue
		}
		if int(s.offset) > len(raw) {
			return nil, fmt.Errorf("ipgeo: section %d offset %d out of range", i, s.offset)
		}
	}
	return h, nil
}

// attach wires the section bytes into the DB and validates the element counts.
func (h *fileHeader) attach(db *DB) error {
	raw := db.raw

	sec := func(i int) ([]byte, uint32) {
		s := h.sections[i]
		if s.offset == 0 && s.count == 0 {
			return nil, 0
		}
		return raw[s.offset:], s.count
	}

	// 1) strings
	if buf, n := sec(secStrings); n > 0 {
		strs, err := parseStrings(buf, int(n))
		if err != nil {
			return err
		}
		db.strings = strs
	}
	// 2) records
	if buf, n := sec(secRecords); n > 0 {
		if len(buf) < int(n)*strideRecord {
			return fmt.Errorf("ipgeo: records section truncated")
		}
		db.records = make([]record, n)
		for i := 0; i < int(n); i++ {
			off := i * strideRecord
			db.records[i] = record{
				country:  u32(buf, off),
				province: u32(buf, off+4),
				city:     u32(buf, off+8),
				isp:      u32(buf, off+12),
			}
		}
	}
	// 3) interval tables
	mk := func(i, stride, keyLen int) (table, error) {
		buf, n := sec(i)
		if int(n)*stride > len(buf) {
			return table{}, fmt.Errorf("ipgeo: section %d truncated (%d entries × %d bytes)", i, n, stride)
		}
		return table{buf: buf, count: int(n), stride: stride, keyLen: keyLen}, nil
	}

	var err error
	if db.v4Region, err = mk(secV4Region, strideInterval4, 4); err != nil {
		return err
	}
	if db.v6Region, err = mk(secV6Region, strideInterval6, 16); err != nil {
		return err
	}
	if db.v4Country, err = mk(secV4Country, strideInterval4, 4); err != nil {
		return err
	}
	if db.v4CNProv, err = mk(secV4CNProv, strideInterval4, 4); err != nil {
		return err
	}
	if db.chinaV4, err = mk(secChinaV4, strideChina4, 4); err != nil {
		return err
	}
	if db.ispV4, err = mk(secISPV4, strideInterval4, 4); err != nil {
		return err
	}
	if db.chinaV6, err = mk(secChinaV6, strideChina6, 16); err != nil {
		return err
	}
	if db.ispV6, err = mk(secISPV6, strideInterval6, 16); err != nil {
		return err
	}
	if buf, n := sec(secSlash32); n > 0 {
		if int(n)*strideSlash32 > len(buf) {
			return fmt.Errorf("ipgeo: /32 country section truncated")
		}
		db.slash32 = slashTable{buf: buf, count: int(n)}
	}
	return nil
}

// parseStrings decodes the string pool. The result is a []string whose backing
// bytes are the loaded file image, so no copy is made.
func parseStrings(buf []byte, count int) ([]string, error) {
	out := make([]string, 0, count)
	off := 0
	for i := 0; i < count; i++ {
		if off+2 > len(buf) {
			return nil, fmt.Errorf("ipgeo: string pool truncated at %d", off)
		}
		n := int(binary.BigEndian.Uint16(buf[off:]))
		off += 2
		if off+n > len(buf) {
			return nil, fmt.Errorf("ipgeo: string %d out of range", i)
		}
		out = append(out, string(buf[off:off+n]))
		off += n
	}
	return out, nil
}

// str resolves a string-pool index; out-of-range indexes become "".
func (db *DB) str(i uint32) string {
	if int(i) < len(db.strings) {
		return db.strings[i]
	}
	return ""
}

// table.search finds the interval containing key (big-endian 4 or 16 bytes).
func (t table) search(key []byte) int {
	lo, hi := 0, t.count-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		off := mid * t.stride
		start := t.buf[off : off+t.keyLen]
		if bytes.Compare(key, start) < 0 {
			hi = mid - 1
			continue
		}
		end := t.buf[off+t.keyLen : off+2*t.keyLen]
		if bytes.Compare(key, end) > 0 {
			lo = mid + 1
			continue
		}
		return mid
	}
	return -1
}

// payloadAt returns the uint32 payload of interval idx, or 0 when none.
func (t table) payloadAt(idx int) uint32 {
	if idx < 0 || idx >= t.count {
		return 0
	}
	return u32(t.buf, idx*t.stride+2*t.keyLen)
}

// lookupSlash32 returns the country string index for an IPv6 address, using the
// /32 key of its first 32 bits.
func (s slashTable) lookup(ip [16]byte) uint32 {
	key := binary.BigEndian.Uint32(ip[0:4])
	lo, hi := 0, s.count-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		off := mid * strideSlash32
		v := binary.BigEndian.Uint32(s.buf[off:])
		switch {
		case v < key:
			lo = mid + 1
		case v > key:
			hi = mid - 1
		default:
			return u32(s.buf, off+4)
		}
	}
	return 0
}
