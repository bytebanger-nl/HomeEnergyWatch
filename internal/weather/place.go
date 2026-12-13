package weather

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
)

// placeKey is the store key of the user's place: only its coordinates,
// rounded to 0.01°; the address it was looked up from is never stored.
const placeKey = "weather_place"

// place returns the stored place, if any (cached after the first read).
func (s *Service) place(ctx context.Context) (Point, bool) {
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	if !s.placeLoaded {
		v, err := s.Store.Setting(ctx, placeKey)
		if err != nil {
			// try again next time; meanwhile the last known place (none
			// before the first read), so a failed read does not switch
			// every source to the station and back
			return s.placeAt, s.placeSet
		}
		s.placeSet = false
		var p Point
		if v != "" && json.Unmarshal([]byte(v), &p) == nil && p.InNL() {
			s.placeAt, s.placeSet = p.Rounded(), true
		}
		s.placeLoaded = true
	}
	return s.placeAt, s.placeSet
}

// Location returns the weather location: the chosen KNMI station, moved to
// the user's place when one is set.
func (s *Service) Location(ctx context.Context) Location {
	loc := StationLocation(s.station(ctx))
	if p, ok := s.place(ctx); ok {
		loc = loc.At(p)
	}
	return loc
}

// PlaceError is why a place could not be set, in Dutch for the user
// (without the address, URLs or keys).
type PlaceError struct {
	Reason   string
	NotFound bool // the address does not exist (or the input was not valid)
	Err      error
}

func (e *PlaceError) Error() string { return e.Reason }
func (e *PlaceError) Unwrap() error { return e.Err }

// PlaceStatus is the weather location with the station HEW suggests for
// it (the nearest; only with a place).
type PlaceStatus struct {
	Location  Location `json:"location"`
	Suggested *Nearest `json:"suggested_station,omitempty"`
}

// PlaceStatus returns the location and, with a place, the nearest station.
func (s *Service) PlaceStatus(ctx context.Context) PlaceStatus {
	loc := s.Location(ctx)
	st := PlaceStatus{Location: loc}
	if loc.Point {
		n := NearestStation(Point{Lat: loc.Lat, Lon: loc.Lon})
		st.Suggested = &n
	}
	return st
}

// SetPlace looks up the place of an address once (Geocoder) and stores
// only its coordinates, rounded to 0.01°. The address itself is not kept,
// logged or returned. Every source then asks for the new location (Kick);
// the data of the old one stays under its own key and is not shown as
// current.
func (s *Service) SetPlace(ctx context.Context, postcode string, number int) (PlaceStatus, error) {
	a, err := ParseAddress(postcode, number)
	if err != nil {
		return PlaceStatus{}, &PlaceError{Reason: err.Error(), NotFound: true, Err: err}
	}
	if s.Geocoder == nil {
		return PlaceStatus{}, &PlaceError{Reason: "adres opzoeken is niet beschikbaar"}
	}
	p, err := s.Geocoder.Geocode(ctx, a)
	switch {
	case errors.Is(err, ErrAddressNotFound):
		return PlaceStatus{}, &PlaceError{Reason: err.Error(), NotFound: true, Err: err}
	case err != nil:
		return PlaceStatus{}, &PlaceError{Reason: "adres opzoeken bij PDOK mislukt: " + lookupText(err), Err: err}
	}
	p = p.Rounded()
	if !p.InNL() {
		return PlaceStatus{}, &PlaceError{Reason: "dit adres ligt niet in Nederland", NotFound: true}
	}
	if err := s.savePlace(ctx, &p); err != nil {
		return PlaceStatus{}, err
	}
	s.Log.Info("weerlocatie ingesteld (afgerond op 0,01°)")
	return s.PlaceStatus(ctx), nil
}

// lookupText is errText for the address lookup: the same reasons, without
// calling PDOK a weather source.
func lookupText(err error) string {
	var he *HTTPError
	if errors.As(err, &he) && he.Status != 429 && he.Status != 401 && he.Status != 403 {
		return "PDOK antwoordde met HTTP " + strconv.Itoa(he.Status)
	}
	return errText(err)
}

// ClearPlace removes the place: the weather goes back to the station's
// coordinates.
func (s *Service) ClearPlace(ctx context.Context) (PlaceStatus, error) {
	if err := s.savePlace(ctx, nil); err != nil {
		return PlaceStatus{}, err
	}
	s.Log.Info("weerlocatie gewist; weer voor de stationslocatie")
	return s.PlaceStatus(ctx), nil
}

// savePlace stores (nil: removes) the place and lets every source ask for
// the new location.
func (s *Service) savePlace(ctx context.Context, p *Point) error {
	v := ""
	if p != nil {
		b, _ := json.Marshal(p)
		v = string(b)
	}
	s.placeMu.Lock()
	err := s.Store.SaveSetting(context.WithoutCancel(ctx), placeKey, v)
	if err == nil {
		s.placeLoaded, s.placeSet = true, p != nil
		if p != nil {
			s.placeAt = *p
		}
	}
	s.placeMu.Unlock()
	if err != nil {
		return err
	}
	s.Kick()
	s.publish(ctx)
	return nil
}
