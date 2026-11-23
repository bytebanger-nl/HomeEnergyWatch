package weather

import "sort"

// DefaultStation is De Bilt, in the middle of the country.
const DefaultStation = 260

// Station is a KNMI weather station that measures the daily mean
// temperature.
type Station struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// stations are the KNMI land stations with a daily mean temperature.
var stations = map[int]string{
	209: "IJmond", 210: "Valkenburg", 215: "Voorschoten", 225: "IJmuiden",
	235: "De Kooy", 240: "Schiphol", 242: "Vlieland", 248: "Wijdenes",
	249: "Berkhout", 251: "Hoorn (Terschelling)", 257: "Wijk aan Zee",
	258: "Houtribdijk", 260: "De Bilt", 265: "Soesterberg", 267: "Stavoren",
	269: "Lelystad", 270: "Leeuwarden", 273: "Marknesse", 275: "Deelen",
	277: "Lauwersoog", 278: "Heino", 279: "Hoogeveen", 280: "Eelde",
	283: "Hupsel", 286: "Nieuw Beerta", 290: "Twenthe", 308: "Cadzand",
	310: "Vlissingen", 319: "Westdorpe", 323: "Wilhelminadorp",
	330: "Hoek van Holland", 340: "Woensdrecht", 344: "Rotterdam",
	348: "Cabauw", 350: "Gilze-Rijen", 356: "Herwijnen", 370: "Eindhoven",
	375: "Volkel", 377: "Ell", 380: "Maastricht", 391: "Arcen",
}

// Stations returns the stations by name.
func Stations() []Station {
	out := make([]Station, 0, len(stations))
	for id, name := range stations {
		out = append(out, Station{ID: id, Name: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// StationName returns the name of a station, "" when unknown.
func StationName(id int) string { return stations[id] }
