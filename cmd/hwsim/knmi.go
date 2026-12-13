package main

import (
	"math"
	"net/http"
	"strconv"
	"time"
)

// knmiHandler fakes the daily data of the KNMI (daggegevens.knmi.nl): a
// daily mean temperature (TG, 0.1 °C) for every day up to yesterday, a
// seasonal curve with a few degrees of weather that differs per day.
func knmiHandler(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	from, err1 := time.Parse("20060102", r.Form.Get("start"))
	to, err2 := time.Parse("20060102", r.Form.Get("end"))
	if err1 != nil || err2 != nil {
		http.Error(w, "bad dates", http.StatusBadRequest)
		return
	}
	station, _ := strconv.Atoi(r.Form.Get("stns"))
	if y := time.Now().AddDate(0, 0, -1); to.After(y) {
		to = y
	}
	type row struct {
		Station int    `json:"station_code"`
		Date    string `json:"date"`
		TG      int    `json:"TG"`
	}
	out := []row{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out = append(out, row{Station: station, Date: d.Format("2006-01-02") + "T00:00:00.000Z", TG: dayTG(d)})
	}
	writeJSON(w, http.StatusOK, out)
}

// dayTG is the simulated daily mean (0.1 °C) of a day (UTC midnight): a
// seasonal curve with a few degrees of weather that differs per day. The
// fake script endpoint and the fake Data Platform serve the same values.
func dayTG(d time.Time) int {
	season := 10.5 - 7*math.Cos(2*math.Pi*float64(d.YearDay()-20)/365.25)
	n := float64(d.Unix()/86400) * 0.7
	weather := 2.5*math.Sin(n) + 1.5*math.Sin(n*0.31+float64(d.Year()))
	return int(math.Round((season + weather) * 10))
}
