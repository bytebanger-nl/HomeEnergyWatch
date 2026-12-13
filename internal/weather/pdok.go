package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Address is a Dutch address as the user typed it in the weather
// settings: only used to look up its place once, never stored, logged or
// returned.
type Address struct {
	Postcode string // "1234AB"
	Number   int
}

// LookupCap is the daily cap of address lookups (each "Opzoeken" in the
// settings is one).
const LookupCap = 30

// ErrBadAddress: the postcode or house number is not valid.
var ErrBadAddress = errors.New("vul een geldige postcode (1234 AB) en een huisnummer in")

// ErrAddressNotFound: the lookup knows no such address.
var ErrAddressNotFound = errors.New("adres niet gevonden; controleer de postcode en het huisnummer")

var postcodeRe = regexp.MustCompile(`^[1-9][0-9]{3}[A-Z]{2}$`)

// ParseAddress checks and normalizes a postcode ("1234 ab" → "1234AB") and
// house number.
func ParseAddress(postcode string, number int) (Address, error) {
	pc := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(postcode), " ", ""))
	if !postcodeRe.MatchString(pc) || number < 1 || number > 99999 {
		return Address{}, ErrBadAddress
	}
	return Address{Postcode: pc, Number: number}, nil
}

// PDOK looks addresses up in the PDOK Locatieserver (free, no key; the
// BAG addresses of the Kadaster): https://api.pdok.nl/bzk/locatieserver/search/v3_1/free.
type PDOK struct {
	BaseURL string // default https://api.pdok.nl; HWLOCAL_PDOK_URL points it at the simulator
	HTTP    *http.Client
}

// pdokAnswer is the part of the Locatieserver's answer HEW reads.
type pdokAnswer struct {
	Response struct {
		NumFound int `json:"numFound"`
		Docs     []struct {
			Centroid string `json:"centroide_ll"`
		} `json:"docs"`
	} `json:"response"`
}

// Geocode returns the place of an address (the centre of the first
// matching address; letters and additions of a number lie within metres of
// it, far below the 0.01° HEW keeps).
func (p *PDOK) Geocode(ctx context.Context, a Address) (Point, error) {
	if _, err := ParseAddress(a.Postcode, a.Number); err != nil {
		return Point{}, err
	}
	base := p.BaseURL
	if base == "" {
		base = "https://api.pdok.nl"
	}
	q := url.Values{
		"q":    {"*:*"},
		"fq":   {"type:adres", "postcode:" + a.Postcode, "huisnummer:" + strconv.Itoa(a.Number)},
		"fl":   {"centroide_ll"},
		"rows": {"1"},
	}
	resp, err := get(ctx, p.HTTP, "pdok", base+"/bzk/locatieserver/search/v3_1/free?"+q.Encode(), nil, false)
	if err != nil {
		return Point{}, err
	}
	defer resp.Body.Close()
	var ans pdokAnswer
	if err := json.NewDecoder(resp.Body).Decode(&ans); err != nil {
		return Point{}, fmt.Errorf("pdok: %w", err)
	}
	if len(ans.Response.Docs) == 0 {
		return Point{}, ErrAddressNotFound
	}
	return parseWKTPoint(ans.Response.Docs[0].Centroid)
}

// parseWKTPoint reads "POINT(lon lat)".
func parseWKTPoint(s string) (Point, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "POINT(") || !strings.HasSuffix(s, ")") {
		return Point{}, errors.New("pdok: geen punt in het antwoord")
	}
	f := strings.Fields(s[len("POINT(") : len(s)-1])
	if len(f) != 2 {
		return Point{}, errors.New("pdok: geen punt in het antwoord")
	}
	lon, err1 := strconv.ParseFloat(f[0], 64)
	lat, err2 := strconv.ParseFloat(f[1], 64)
	if err1 != nil || err2 != nil {
		return Point{}, errors.New("pdok: geen punt in het antwoord")
	}
	return Point{Lat: lat, Lon: lon}, nil
}
