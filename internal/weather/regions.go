package weather

import "strings"

// Provinces (and the Wadden Islands, a warning region of their own) of the
// stations, for the official warnings: a warning about a region counts
// for the stations in it. A station on the coast belongs to its province;
// the coastal water regions (EMMA_ID NL8xx) never count.
const (
	provGroningen     = "Groningen"
	provFriesland     = "Friesland"
	provDrenthe       = "Drenthe"
	provOverijssel    = "Overijssel"
	provFlevoland     = "Flevoland"
	provGelderland    = "Gelderland"
	provUtrecht       = "Utrecht"
	provNoordHolland  = "Noord-Holland"
	provZuidHolland   = "Zuid-Holland"
	provZeeland       = "Zeeland"
	provNoordBrabant  = "Noord-Brabant"
	provLimburg       = "Limburg"
	provWaddenIslands = "Waddeneilanden"
)

// stationRegions are the warning regions of each station.
var stationRegions = map[int][]string{
	209: {provNoordHolland}, 210: {provZuidHolland}, 215: {provZuidHolland}, 225: {provNoordHolland},
	235: {provNoordHolland}, 240: {provNoordHolland}, 242: {provWaddenIslands, provFriesland}, 248: {provNoordHolland},
	249: {provNoordHolland}, 251: {provWaddenIslands, provFriesland}, 257: {provNoordHolland},
	258: {provFlevoland}, 260: {provUtrecht}, 265: {provUtrecht}, 267: {provFriesland},
	269: {provFlevoland}, 270: {provFriesland}, 273: {provFlevoland}, 275: {provGelderland},
	277: {provGroningen}, 278: {provOverijssel}, 279: {provDrenthe}, 280: {provDrenthe},
	283: {provGelderland}, 286: {provGroningen}, 290: {provOverijssel}, 308: {provZeeland},
	310: {provZeeland}, 319: {provZeeland}, 323: {provZeeland},
	330: {provZuidHolland}, 340: {provNoordBrabant}, 344: {provZuidHolland},
	348: {provUtrecht}, 350: {provNoordBrabant}, 356: {provGelderland}, 370: {provNoordBrabant},
	375: {provNoordBrabant}, 377: {provLimburg}, 380: {provLimburg}, 391: {provLimburg},
}

// regionEMMA are the EMMA_IDs of the land regions as seen in the MeteoAlarm
// feed for the Netherlands (renumbered in July 2026). Regions whose code
// was not seen yet are matched by name only.
var regionEMMA = map[string]string{
	provGroningen: "NL007", provZuidHolland: "NL009", provZeeland: "NL010",
	provNoordHolland: "NL011", provLimburg: "NL012", provNoordBrabant: "NL013",
	provGelderland: "NL014", provUtrecht: "NL015", provOverijssel: "NL016",
	provFriesland: "NL017",
}

// regionNames are the names of a region in the warnings (Dutch and
// English), lower case.
var regionNames = map[string][]string{
	provGroningen: {"groningen"}, provFriesland: {"friesland", "fryslân", "fryslan"},
	provDrenthe: {"drenthe"}, provOverijssel: {"overijssel"}, provFlevoland: {"flevoland"},
	provGelderland: {"gelderland"}, provUtrecht: {"utrecht"},
	provNoordHolland: {"noord-holland", "north holland", "north-holland"},
	provZuidHolland:  {"zuid-holland", "south holland", "south-holland"},
	provZeeland:      {"zeeland"}, provNoordBrabant: {"noord-brabant", "north brabant", "north-brabant"},
	provLimburg: {"limburg"}, provWaddenIslands: {"waddeneilanden", "wadden islands"},
}

// AreaFor returns where the warnings of a location are looked for: its
// public (rounded) coordinates and the regions of its station.
func AreaFor(loc Location) Area {
	a := Area{Lat: loc.Lat, Lon: loc.Lon}
	for _, r := range stationRegions[loc.Station] {
		if code := regionEMMA[r]; code != "" {
			a.Regions = append(a.Regions, code)
		}
		a.Names = append(a.Names, regionNames[r]...)
	}
	return a
}

// namesMatch reports whether an area description names one of the
// regions as a whole ("A, B en delen van: C" names A and B, not C).
func namesMatch(desc string, names []string) bool {
	d := strings.ToLower(desc)
	for _, cut := range []string{"delen van", "parts of"} {
		if i := strings.Index(d, cut); i >= 0 {
			d = d[:i]
		}
	}
	for _, n := range names {
		if i := strings.Index(d, n); i >= 0 {
			before := i == 0 || !isLetter(d[i-1])
			after := i+len(n) == len(d) || !isLetter(d[i+len(n)])
			if before && after {
				return true
			}
		}
	}
	return false
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 0x80 }
