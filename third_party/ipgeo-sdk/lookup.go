package ipgeo

import (
	"net/netip"
	"strings"
)

// Address classes; the same semantics as the server's netx package so that a
// SDK user and an API caller agree on private/CGNAT/reserved space.
type addrClass uint8

const (
	classPublic addrClass = iota
	classPrivate
	classCGNAT
	classReserved
	classUnspecified
	classMulticast
)

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	reservedV4  = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
	}
	reservedV6 = []netip.Prefix{
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2001:10::/28"),
		netip.MustParsePrefix("64:ff9b::/96"),
	}
)

// classify buckets an address. The bool result is false only for invalid input.
func classify(ip netip.Addr) (addrClass, bool) {
	if !ip.IsValid() {
		return classUnspecified, false
	}
	if ip.Is4() {
		switch {
		case ip.IsUnspecified():
			return classUnspecified, true
		case ip.IsLoopback(), ip.IsPrivate(), ip.IsLinkLocalUnicast():
			return classPrivate, true
		case ip.IsMulticast():
			return classMulticast, true
		}
		if cgnatPrefix.Contains(ip) {
			return classCGNAT, true
		}
		for _, p := range reservedV4 {
			if p.Contains(ip) {
				return classReserved, true
			}
		}
		return classPublic, true
	}
	switch {
	case ip.IsUnspecified(), ip.IsLoopback(), ip.IsPrivate(), ip.IsLinkLocalUnicast():
		return classPrivate, true
	case ip.IsMulticast():
		return classMulticast, true
	}
	for _, p := range reservedV6 {
		if p.Contains(ip) {
			return classReserved, true
		}
	}
	return classPublic, true
}

// isChinaRegion reports whether cc belongs to the domestic province path.
func isChinaRegion(cc string) bool {
	switch cc {
	case "CN", "HK", "MO", "TW":
		return true
	}
	return false
}

// facts is the normalised input of the decision step, mirroring the server's
// base.Answer so that SDK and API answers agree on offline-only data.
type facts struct {
	haveReg  bool
	regCC    string
	regProv  string
	regCity  string
	regISP   string
	ccDB     string
	provDB   string
	ispLabel string
}

// lookup4 resolves an IPv4 address.
func (db *DB) lookup4(ip netip.Addr, res *Result) {
	a4 := ip.As4()
	key := a4[:]

	var f facts
	if i := db.v4Region.search(key); i >= 0 {
		if p := int(db.v4Region.payloadAt(i)); p < len(db.records) {
			r := db.records[p]
			f.haveReg = true
			f.regCC = db.str(r.country)
			f.regProv = db.str(r.province)
			f.regCity = db.str(r.city)
			f.regISP = db.str(r.isp)
		}
	}
	if i := db.v4Country.search(key); i >= 0 {
		f.ccDB = db.str(db.v4Country.payloadAt(i))
	}
	if i := db.v4CNProv.search(key); i >= 0 {
		f.provDB = db.str(db.v4CNProv.payloadAt(i))
	}
	if i := db.ispV4.search(key); i >= 0 {
		f.ispLabel = db.str(db.ispV4.payloadAt(i))
	}

	china := db.chinaV4.search(key) >= 0 || isChinaRegion(f.ccDB) || isChinaRegion(f.regCC)
	decide(res, f, china)
}

// lookup6 resolves an IPv6 address: the province path comes from the ip2region
// v6 table (CN/HK/MO/TW only), the foreign country from the DB-IP /32 table.
func (db *DB) lookup6(ip netip.Addr, res *Result) {
	a16 := ip.As16()
	key := a16[:]

	var f facts
	if i := db.v6Region.search(key); i >= 0 {
		if p := int(db.v6Region.payloadAt(i)); p < len(db.records) {
			r := db.records[p]
			f.haveReg = true
			f.regCC = db.str(r.country)
			f.regProv = db.str(r.province)
			f.regCity = db.str(r.city)
			f.regISP = db.str(r.isp)
		}
	}
	f.ccDB = db.str(db.slash32.lookup(a16))

	china := db.chinaV6.search(key) >= 0 || isChinaRegion(f.ccDB) || isChinaRegion(f.regCC)
	decide(res, f, china)
}

// decide is the SDK's offline adjudicator: it mirrors internal/adjudicate with
// a nil Evidence value (the SDK never talks to the network).
func decide(res *Result, f facts, china bool) {
	res.ISP = f.ispLabel
	if res.ISP == "" {
		res.ISP = f.regISP
	}
	if china {
		decideChina(res, f)
		return
	}
	decideWorld(res, f)
}

func decideChina(res *Result, f facts) {
	switch {
	case isChinaRegion(f.regCC):
		res.Country = f.regCC
	case isChinaRegion(f.ccDB):
		res.Country = f.ccDB
	default:
		res.Country = "CN"
	}

	dProv := f.provDB
	xProv := f.regProv
	// Municipalities repeat the province as the city; drop that duplicate.
	xCity := cleanCity(f.regCity, firstNonEmpty(dProv, xProv))

	switch {
	case xProv != "" && dProv != "" && xProv == dProv:
		res.Province = xProv
		res.Level = LevelProvince
		res.Confidence = 90
		if xCity != "" {
			res.City = xCity
			res.Level = LevelCity
		}
	case xProv != "" && dProv != "" && xProv != dProv:
		res.Province = xProv
		res.Level = LevelProvince
		res.Confidence = 70
		res.Flags |= FlagConflict
	case xProv != "":
		res.Province = xProv
		if xCity != "" {
			res.City = xCity
			res.Level = LevelCity
			res.Confidence = 90
		} else {
			res.Level = LevelProvince
			res.Confidence = 75
		}
	case dProv != "":
		res.Province = dProv
		res.Level = LevelProvince
		res.Confidence = 75
	default:
		res.Level = LevelCountry
		res.Confidence = 60
	}
}

func decideWorld(res *Result, f facts) {
	cc := f.ccDB
	if cc == "" {
		cc = f.regCC
	}
	if cc == "" {
		res.Level = LevelUnknown
		res.Confidence = 0
		return
	}
	res.Country = cc

	if f.ccDB != "" && f.regCC != "" && f.ccDB != f.regCC {
		// Cross-library country conflict: keep DB-IP, drop the city.
		res.Level = LevelCountry
		res.Confidence = 60
		res.Flags |= FlagConflict
		return
	}
	if f.haveReg {
		if city := cleanCity(f.regCity, ""); city != "" {
			res.City = city
			res.Level = LevelCity
			res.Confidence = 88
			return
		}
	}
	res.Level = LevelCountry
	res.Confidence = 95
}

func cleanCity(city, province string) string {
	city = strings.TrimSpace(city)
	if city == "" || city == "0" {
		return ""
	}
	if province != "" && city == province {
		return ""
	}
	switch city {
	case "Reserved", "Unknown", "未知":
		return ""
	}
	return city
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
