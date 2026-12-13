package weather

import (
	"math"
	"sort"
)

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

// coords are the public coordinates of the stations (KNMI station list,
// WGS84 degrees). Requests to a weather source send them rounded to 0.1°
// (StationLocation).
var coords = map[int]struct{ lat, lon float64 }{
	209: {52.465, 4.518}, 210: {52.171, 4.430}, 215: {52.141, 4.437}, 225: {52.463, 4.555},
	235: {52.928, 4.781}, 240: {52.318, 4.790}, 242: {53.241, 4.921}, 248: {52.634, 5.174},
	249: {52.644, 4.979}, 251: {53.392, 5.346}, 257: {52.506, 4.603}, 258: {52.649, 5.401},
	260: {52.100, 5.180}, 265: {52.130, 5.274}, 267: {52.898, 5.384}, 269: {52.458, 5.520},
	270: {53.224, 5.752}, 273: {52.703, 5.888}, 275: {52.056, 5.873}, 277: {53.413, 6.200},
	278: {52.435, 6.259}, 279: {52.750, 6.574}, 280: {53.125, 6.585}, 283: {52.069, 6.657},
	286: {53.196, 7.150}, 290: {52.274, 6.891}, 308: {51.381, 3.379}, 310: {51.442, 3.596},
	319: {51.226, 3.861}, 323: {51.527, 3.884}, 330: {51.992, 4.122}, 340: {51.449, 4.342},
	344: {51.962, 4.447}, 348: {51.970, 4.926}, 350: {51.566, 4.936}, 356: {51.859, 5.146},
	370: {51.451, 5.377}, 375: {51.659, 5.707}, 377: {51.198, 5.763}, 380: {50.906, 5.762},
	391: {51.498, 6.197},
}

// Nearest is the station closest to a point, with the distance.
type Nearest struct {
	ID   int     `json:"id"`
	Name string  `json:"name"`
	KM   float64 `json:"km"` // rounded to whole km
}

// NearestStation returns the station closest to a point (great-circle
// distance), the one HEW suggests for a looked-up place.
func NearestStation(p Point) Nearest {
	var best Nearest
	bestD := math.Inf(1)
	for id, c := range coords {
		d := distanceKM(p.Lat, p.Lon, c.lat, c.lon)
		if d < bestD || (d == bestD && id < best.ID) {
			bestD, best = d, Nearest{ID: id, Name: StationName(id)}
		}
	}
	best.KM = math.Round(bestD)
	return best
}

// distanceKM is the great-circle distance between two points (haversine).
func distanceKM(lat1, lon1, lat2, lon2 float64) float64 {
	const earth = 6371.0
	rad := math.Pi / 180
	dlat, dlon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dlat/2)*math.Sin(dlat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dlon/2)*math.Sin(dlon/2)
	return 2 * earth * math.Asin(math.Sqrt(a))
}
