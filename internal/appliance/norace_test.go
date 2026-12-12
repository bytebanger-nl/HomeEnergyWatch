//go:build !race

package appliance

// raceEnabled: timings are not measured under the race detector.
const raceEnabled = false
