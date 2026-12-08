// Package ipgeo is a small, dependency-free reader for the static IP resource
// file produced by the ipgeo project (a merged snapshot of ip2region,
// DB-IP City Lite, china-operator-ip and the APNIC delegation table).
//
// Design goals:
//   - zero third-party dependencies (stdlib only: net/netip, os, encoding/binary);
//   - one static file, loaded once, immutable afterwards, safe for concurrent use;
//   - no network access and no configuration: `db, err := ipgeo.Open("ipgeo.ipdb")`.
//
// The result deliberately mirrors the server's offline (no-evidence) decision
// rules, so a SDK user gets the same country/province/city/ISP as the API when
// no background evidence has been collected for the segment.
package ipgeo

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sync"
)

// Level is the granularity the answer actually reached.
type Level uint8

const (
	LevelUnknown Level = iota
	LevelCountry
	LevelProvince
	LevelCity
)

func (l Level) String() string {
	switch l {
	case LevelCountry:
		return "country"
	case LevelProvince:
		return "province"
	case LevelCity:
		return "city"
	default:
		return "unknown"
	}
}

// Flags is a bit mask; it exists so that Result stays small and allocation-free.
type Flags uint8

const (
	FlagPrivate  Flags = 1 << iota // RFC1918 / ULA / loopback / link-local
	FlagCGNAT                      // 100.64.0.0/10
	FlagReserved                   // documentation, benchmarking, future use
	FlagConflict                   // the two libraries disagree on country/province
)

func (f Flags) Has(x Flags) bool { return f&x != 0 }

func (f Flags) String() string {
	if f == 0 {
		return ""
	}
	out := make([]string, 0, 4)
	for _, p := range []struct {
		bit Flags
		s   string
	}{
		{FlagPrivate, "private"},
		{FlagCGNAT, "cgnat"},
		{FlagReserved, "reserved"},
		{FlagConflict, "conflict"},
	} {
		if f.Has(p.bit) {
			out = append(out, p.s)
		}
	}
	res := ""
	for i, s := range out {
		if i > 0 {
			res += ","
		}
		res += s
	}
	return res
}

// Result is one lookup answer. String fields are substrings of the loaded
// string pool, so they are safe to keep.
type Result struct {
	IP         netip.Addr
	Country    string // ISO 3166-1 alpha-2; "" when unknown
	Province   string // Chinese province name (CN/HK/MO/TW only)
	City       string
	ISP        string // 电信/联通/移动/教育网/科技网/鹏博士
	Level      Level
	Confidence uint8
	Flags      Flags
}

// IsUnknown reports whether nothing at all could be resolved.
func (r Result) IsUnknown() bool { return r.Level == LevelUnknown || r.Country == "" }

// IsChina reports whether the answer is mainland China, Hong Kong, Macao or Taiwan.
func (r Result) IsChina() bool {
	switch r.Country {
	case "CN", "HK", "MO", "TW":
		return true
	}
	return false
}

// String renders a compact single-line representation for logs and debugging.
func (r Result) String() string {
	s := r.IP.String() + " " + r.Country
	if r.Province != "" {
		s += "/" + r.Province
	}
	if r.City != "" {
		s += "/" + r.City
	}
	if r.ISP != "" {
		s += " " + r.ISP
	}
	return fmt.Sprintf("%s (%s, conf=%d)", s, r.Level, r.Confidence)
}

// Meta describes the data file; it is decoded from the embedded JSON blob.
type Meta struct {
	Version string   `json:"version"`
	BuiltAt string   `json:"built_at"`
	Sources []string `json:"sources"`
	Counts  struct {
		V4Region  int `json:"v4_region"`
		V6Region  int `json:"v6_region"`
		V4Country int `json:"v4_country"`
		V4CNProv  int `json:"v4_cn_province"`
		V6Slash32 int `json:"v6_slash32"`
		ChinaV4   int `json:"china_v4"`
		ISPv4     int `json:"isp_v4"`
		ChinaV6   int `json:"china_v6"`
		ISPv6     int `json:"isp_v6"`
		Records   int `json:"records"`
		Strings   int `json:"strings"`
	} `json:"counts"`
}

// DB is an opened, immutable IP resource file.
type DB struct {
	raw     []byte
	meta    Meta
	strings []string
	records []record

	v4Region  table // ip2region v4 intervals (world)
	v6Region  table // ip2region v6 intervals (CN/HK/MO/TW only)
	v4Country table // DB-IP v4 country intervals
	v4CNProv  table // DB-IP v4 CN province intervals
	slash32   slashTable
	chinaV4   table // china-operator-ip + APNIC CN, IPv4
	ispV4     table // per-operator ISP labels, IPv4
	chinaV6   table // china-operator-ip + APNIC CN, IPv6
	ispV6     table // per-operator ISP labels, IPv6

	closeOnce sync.Once
}

// table is a sorted, fixed-stride interval table over big-endian address keys.
type table struct {
	buf     []byte
	count   int
	stride  int
	keyLen  int // 4 or 16
	payload int // retained for documentation; payload offset is 2*keyLen
}

// slashTable is a sorted exact-match table keyed by the first 32 bits of an IPv6
// address (one entry per /32), used for foreign IPv6 country resolution.
type slashTable struct {
	buf   []byte
	count int
}

// record is an ip2region region tuple of string-pool indexes.
type record struct {
	country, province, city, isp uint32
}

// Open opens the static resource file. The whole file is loaded into memory
// once (about a dozen MB); lookups then need no syscalls and are safe from
// any number of goroutines.
func Open(path string) (*DB, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("ipgeo: open resource: %w", err)
	}
	return OpenBytes(b)
}

// OpenBytes is Open for an already-loaded byte slice (embed.FS users).
func OpenBytes(raw []byte) (*DB, error) {
	h, err := parseHeader(raw)
	if err != nil {
		return nil, err
	}
	db := &DB{raw: raw, meta: h.meta}
	if err := h.attach(db); err != nil {
		return nil, err
	}
	return db, nil
}

// Close releases the file image. Lookups after Close return unknown results;
// the method is idempotent.
func (db *DB) Close() error {
	db.closeOnce.Do(func() {
		db.raw = nil
		db.strings = nil
		db.records = nil
		db.v4Region = table{}
		db.v6Region = table{}
		db.v4Country = table{}
		db.v4CNProv = table{}
		db.slash32 = slashTable{}
		db.chinaV4 = table{}
		db.ispV4 = table{}
		db.chinaV6 = table{}
		db.ispV6 = table{}
	})
	return nil
}

// Meta returns the embedded data description.
func (db *DB) Meta() Meta { return db.meta }

// Version returns the data bundle version (e.g. "2026.12.08").
func (db *DB) Version() string { return db.meta.Version }

// Size returns the in-memory image size in bytes.
func (db *DB) Size() int { return len(db.raw) }

// Lookup resolves an address. It never blocks, never allocates on the fast
// path, and never panics.
func (db *DB) Lookup(ip netip.Addr) Result {
	res := Result{IP: ip}
	if !ip.IsValid() {
		return res
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
		res.IP = ip
	}
	if db == nil || db.raw == nil {
		return res
	}
	class, ok := classify(ip)
	if class != classPublic || !ok {
		switch class {
		case classCGNAT:
			res.Flags = FlagCGNAT
		case classPrivate:
			res.Flags = FlagPrivate
		case classReserved, classUnspecified, classMulticast:
			res.Flags = FlagReserved
		}
		return res
	}
	if ip.Is4() {
		db.lookup4(ip, &res)
	} else {
		db.lookup6(ip, &res)
	}
	return res
}

// LookupString is Lookup with strict parsing of a textual address.
func (db *DB) LookupString(s string) (Result, error) {
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return Result{}, err
	}
	return db.Lookup(ip), nil
}

// checkMagic validates a resource file without loading it.
func checkMagic(raw []byte) error {
	if len(raw) < headerSize {
		return errors.New("ipgeo: resource file too small")
	}
	if string(raw[0:8]) != magic {
		return fmt.Errorf("ipgeo: bad magic %q", string(raw[0:8]))
	}
	return nil
}

var errClosed = errors.New("ipgeo: database closed")

// ensure open; used by internal helpers.
func (db *DB) ok() bool { return db != nil && db.raw != nil }

// u16 reads a big-endian uint16 at off.
func u16(b []byte, off int) uint16 { return binary.BigEndian.Uint16(b[off:]) }

// u32 reads a big-endian uint32 at off.
func u32(b []byte, off int) uint32 { return binary.BigEndian.Uint32(b[off:]) }
