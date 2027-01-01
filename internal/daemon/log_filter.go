package daemon

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"freedo/tado"
)

// zoneFilter leaves the lines of other rooms out of a log export. A line that
// names no room that the filter can tell stays: a restart, the bridge, a warning,
// and a device under a name it no longer has. Such a line is often the cause of
// what the rooms show, and a line that is missing without a word misleads.
type zoneFilter struct {
	// labels turns the label of a device into its short id.
	labels *logCleaner
	// zones maps a short id to the zones of the device.
	zones map[string][]int
}

var (
	lineZone = regexp.MustCompile(`\bzones? (\d+|\[[\d ]+\])|/z/(\d+)\b`)
	// A short id counts only after one of these words: a message id or a tag has
	// four digits too.
	lineDevice = regexp.MustCompile(`(?:\b(?:short|node|src|src_node)=|\b(?:from|on|device) |\b(?:device|serial|eui)-)([0-9a-f]{4})\b`)
	lineNumber = regexp.MustCompile(`\d+`)
)

func newZoneFilter(in *tado.Install) *zoneFilter {
	f := &zoneFilter{labels: newLogCleaner(), zones: map[string][]int{}}
	marks := map[string]string{}
	for i := range in.Devices {
		dev := &in.Devices[i]
		// Two devices can share a label: the line then belongs to the rooms of both.
		if label := strings.TrimSpace(dev.Label); label != "" {
			marks[label] += " device-" + dev.Short() + " "
		}
	}
	for label, mark := range marks {
		f.labels.add(label, mark)
	}
	f.labels.sort()
	for i := range in.Zones {
		n := in.Zones[i].Number
		members, _ := in.ZoneMembers(n)
		for _, m := range members {
			f.zones[m.Short()] = append(f.zones[m.Short()], n)
		}
	}
	return f
}

// keep returns the lines of the wanted zones and the lines of no zone.
func (f *zoneFilter) keep(lines []string, want []int) []string {
	var out []string
	for _, line := range lines {
		of := f.zonesOf(line)
		if len(of) == 0 || slices.ContainsFunc(of, func(n int) bool { return slices.Contains(want, n) }) {
			out = append(out, line)
		}
	}
	return out
}

// zonesOf returns the zones a line names, by number or by one of their devices.
func (f *zoneFilter) zonesOf(line string) []int {
	line = f.labels.replaceNames(line)
	var zones []int
	for _, m := range lineZone.FindAllStringSubmatch(line, -1) {
		for _, s := range lineNumber.FindAllString(m[1]+m[2], -1) {
			if n, err := strconv.Atoi(s); err == nil {
				zones = append(zones, n)
			}
		}
	}
	for _, m := range lineDevice.FindAllStringSubmatch(line, -1) {
		zones = append(zones, f.zones[m[1]]...)
	}
	return zones
}

// newNameHider returns a cleaner that replaces every name of the installation,
// also one that says only what a room is. The label of a device goes too: it
// often holds the name of its room.
func newNameHider(in *tado.Install) *logCleaner {
	c := newLogCleaner()
	for i := range in.Circuits {
		c.add(in.Circuits[i].Name, "circuit-"+strconv.Itoa(in.Circuits[i].ID))
	}
	for i := range in.Zones {
		c.add(in.Zones[i].Name, "room-"+strconv.Itoa(in.Zones[i].Number))
	}
	labels := map[string]string{}
	for i := range in.Devices {
		dev := &in.Devices[i]
		mark := "device-" + dev.Short()
		// A label of two devices does not say which one the line means.
		if other := labels[dev.Label]; other != "" {
			mark = other + "/" + mark
		}
		labels[dev.Label] = mark
		c.add(dev.Label, mark)
	}
	c.sort()
	return c
}
