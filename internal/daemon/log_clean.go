package daemon

// log_clean: removes private data from a log line before the daemon stores it.
//
// The stored log exists to be attached to a public issue, so the rules of
// SECURITY.md and of the bug report template are the minimum: no serial number,
// EUI, home id, token, key or raw frame. Addresses of the local network, file
// paths and the names of people go too. The short id of a device stays: it
// tells the devices apart and a report is useless without it.
//
// A line is cleaned when it is written, not when it is exported. A name that the
// user changes or deletes later is still known then, and no raw copy is on disk.

import (
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"freedo/tado"
)

// withheldLine stands for a line of a shape the cleaner does not know: a line of
// a library, or a new one of the daemon that nobody has looked at yet.
const withheldLine = "[line withheld]"

// knownLine matches the start of the lines the daemon writes itself.
// TestEveryLogLineIsKnown fails for a log call that it does not cover. Read such
// a line for private data before you add it here.
var knownLine = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`API: `, `CSL queue`, `WARNING: `, `airtime: `, `async (?:batch )?tx: `, `beacon: `, `boiler: `,
	`boost restore: `, `bridge: `, `bridge present on-air`, `circuit `, `csl (?:ack|follow|tx)\b`, `daemon: `,
	`device `, `dropped the sched document of `, `dry-run \[`, `fault-injection: `, `freedo: `,
	`home change overlay end: `, `immediate tx: `, `ingress: `, `link maintenance: `, `listen before talk: `,
	`open window report from `, `pair window: `, `persist `, `preset "`, `program presets: `,
	`queued dispatch: `, `radio: `, `receiver calibration: `, `replay: `, `restore the warm state: `,
	`router advertisement burst: `, `rx `, `state: `, `statistics: `, `stored? airtime: `,
	`synthesizer(?: calibration)?: `, `the hot-water program of `, `tune frame `, `tx \[`, `warning: `,
	`zones? `, `zone_program `,
}, `|`) + `)`)

// deviceLine matches the lines that begin with the name of a device.
var deviceLine = regexp.MustCompile(` PUT d/| reports zone control mode | (?:entered|left|changed) fallback | deferred: |: dropped CRC-failed frame `)

func known(line string) bool { return knownLine.MatchString(line) || deviceLine.MatchString(line) }

// A pattern replaces what has a recognisable form, whether or not the
// installation knows the value: a device of a neighbour is in the log too.
// The order matters: a URL holds an address, and an EUI can be part of a path.
var privatePatterns = []struct {
	// hints are lower-case texts, one of which each match holds: the search for a
	// text is much faster than the expression. Nil runs the expression always.
	hints []string
	re    *regexp.Regexp
	with  string
}{
	{[]string{"home assistant user"}, regexp.MustCompile(`Home Assistant user "(?:[^"\\]|\\.)*"`), `Home Assistant user [user]`},
	{[]string{"://"}, regexp.MustCompile(`\b(?:tcp|https?|wss?)://[^\s"]+`), `[address]`},
	{[]string{"@"}, regexp.MustCompile(`\b[\w.+-]+@[\w-]+(?:\.[\w-]+)+\b`), `[address]`},
	{[]string{"/dev/serial/"}, regexp.MustCompile(`/dev/serial/[^\s:"]+`), `[port]`},
	{[]string{"/"}, regexp.MustCompile(`/(?:home|Users|root|mnt|media|srv|opt|var|data|share|tmp|config)/[^\s:"]+`), `[path]`},
	{[]string{":", "-"}, regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5,}[0-9a-f]{2}\b`), `[id]`},
	{[]string{"-"}, regexp.MustCompile(`(?i)\b[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`), `[id]`},
	{[]string{"["}, regexp.MustCompile(`\[[0-9a-fA-F:]*:[0-9a-fA-F:.]*(?:%\w+)?\](?::\d+)?`), `[address]`},
	{[]string{":"}, regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:){3,7}:?[0-9a-f]{1,4}|(?:[0-9a-f]{1,4}:)+:(?:[0-9a-f]{1,4}:?)*|::[0-9a-f]{1,4}(?::[0-9a-f]{1,4})*`), `[address]`},
	{[]string{"."}, regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b(?::\d+)?`), `[address]`},
	{[]string{"lookup "}, regexp.MustCompile(`(?i)\blookup \S+`), `lookup [address]`},
	{[]string{".local", ".lan", ".home", ".internal", ".fritz.box"}, regexp.MustCompile(`(?i)\b[\w-]+(?:\.[\w-]+)*\.(?:local|lan|home|internal|fritz\.box|localdomain)\b(?::\d+)?`), `[address]`},
	{nil, regexp.MustCompile(`(?i)\b[a-z]{2}\d{10}\b`), `[serial]`},
	{[]string{"h/"}, regexp.MustCompile(`\bh/\d+`), `h/[home]`},
	{[]string{"home="}, regexp.MustCompile(`\bhome=\d+`), `home=[home]`},
	// The head of a frame with a bad CRC is raw radio data.
	{[]string{"head="}, regexp.MustCompile(`\bhead=[0-9a-fA-F]+`), `head=[frame]`},
	// An EUI, a key, a token or a payload. Short values of a tag stay.
	{nil, regexp.MustCompile(`(?i)\b[0-9a-f]{16,}\b`), `[id]`},
}

var (
	// A client of the API names the sensor of a room temperature with free text.
	tempSource = regexp.MustCompile(` C \((.*)\)(,? demand )`)
	// A preset name is free text of the user.
	presetName = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"( \(id \d+\))`)

	shortID     = regexp.MustCompile(`^[0-9a-f]{4}$`)
	placeholder = regexp.MustCompile(`^(?:\[[a-z]+\]|(?:serial|device|room|circuit)-[0-9a-f]+)$`)
)

// neutralWords are the words of a name that says what a room or a device is and
// not whose it is. A name stays in the log only when it holds nothing else, so
// "Living room" stays and "Anna's room" goes. A word that is missing here costs
// a report a room name. A first name in this list would publish it.
var neutralWords = func() map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.Fields(`
		living room rooms bedroom bed bath bathroom kitchen dining hall hallway corridor entrance office study
		guest guests children child kids nursery laundry utility storage pantry basement cellar attic garage
		workshop hobby gym wc toilet shower landing stairs staircase lounge conservatory porch floor ground
		upstairs downstairs first second third upper lower left right front back rear big small large little
		north south east west middle main master home house flat apartment new old the and
		valve radiator heater heating thermostat sensor wall wireless receiver temperature window door boiler
		hot water underfloor circuit zone device default away holiday summer winter spring autumn week weekend
		wohnzimmer schlafzimmer kinderzimmer arbeitszimmer esszimmer badezimmer gästezimmer gaestezimmer
		gästebad gaestebad gäste gaeste gast kinder kind bad küche kueche flur diele gang eingang büro buero
		wohnküche wohnbereich essbereich ankleide ankleidezimmer abstellraum hauswirtschaftsraum hwr waschküche
		waschkueche keller dachboden dachgeschoss erdgeschoss obergeschoss untergeschoss dg eg og ug kg
		hobbyraum hobbykeller partykeller werkstatt spielzimmer musikzimmer fitnessraum wintergarten galerie
		treppenhaus treppe vorraum zimmer raum toilette dusche haus wohnung büroraum studio
		heizkörper heizkoerper heizung ventil fühler fuehler wand funk empfänger temperatur fenster tür tuer
		kessel warmwasser fußbodenheizung fussbodenheizung heizkreis kreis gerät geraet standard urlaub
		sommer woche wochenende links rechts mitte oben unten vorne hinten vorn groß gross klein
		großes grosses kleines großer kleiner neu alt nord süd sued ost im am und der die das
		soggiorno salotto cucina camera letto bagno cameretta bambini ospiti ospite studio ufficio corridoio
		ingresso sala pranzo cantina soffitta mansarda lavanderia ripostiglio taverna garage scale piano terra
		primo secondo terzo superiore inferiore destra sinistra grande piccolo piccola casa matrimoniale
		valvola radiatore termosifone termostato sensore riscaldamento caldaia acqua calda finestra porta
		circuito zona predefinito vacanza estate inverno settimana di da del della e
		salon séjour sejour cuisine chambre chambres salle bain bains manger bureau couloir entrée entree hall
		enfant enfants ami amis parents parentale cave grenier buanderie cellier atelier véranda veranda étage
		etage rez chaussée chaussee premier deuxième droite gauche grand grande petit petite maison
		vanne radiateur chauffage capteur mur chaudière chaudiere eau chaude fenêtre porte circuit défaut
		vacances été ete hiver semaine de du des la le les l d et`) {
		words[w] = true
	}
	return words
}()

// neutralName reports whether a name holds no word outside neutralWords.
func neutralName(name string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !wordRune(r) }) {
		if neutralWords[w] {
			continue
		}
		// "Bath 2", "Kitchen2" and "Room A" are neutral. A long number can be a
		// telephone number or an id.
		stem := strings.TrimRightFunc(w, unicode.IsDigit)
		if len(w)-len(stem) > 3 || stem != "" && !neutralWords[stem] {
			return false
		}
	}
	return true
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }

// logCleaner removes the private data from a line. It keeps every name it ever
// learned, so a line that is written during a change still loses the old one.
type logCleaner struct {
	mu sync.RWMutex
	// names maps a literal value of the installation to its replacement. order
	// holds the keys, longest first: one name can begin with another.
	names map[string]string
	order []string
}

// newLogCleaner returns a cleaner that also removes each of the secrets.
func newLogCleaner(secrets ...string) *logCleaner {
	c := &logCleaner{names: map[string]string{}}
	for _, s := range secrets {
		c.add(s, "[secret]")
	}
	c.sort()
	return c
}

func (c *logCleaner) add(value, with string) {
	if value = strings.TrimSpace(value); value == "" {
		return
	}
	c.names[value] = with
	// A %q verb escapes a quote or a rune that is not printable.
	if q := strconv.Quote(value); q[1:len(q)-1] != value {
		c.names[q[1:len(q)-1]] = with
	}
}

func (c *logCleaner) sort() {
	c.order = c.order[:0]
	for name := range c.names {
		c.order = append(c.order, name)
	}
	slices.SortFunc(c.order, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
}

// learn adds the identifiers and the names of an installation.
func (c *logCleaner) learn(in *tado.Install) {
	if in == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range in.Circuits {
		if x := &in.Circuits[i]; !neutralName(x.Name) {
			c.add(x.Name, "circuit-"+strconv.Itoa(x.ID))
		}
	}
	for i := range in.Devices {
		dev := &in.Devices[i]
		short := dev.Short()
		c.add(dev.Serial, "serial-"+short)
		if !neutralName(dev.Label) {
			c.add(dev.Label, "device-"+short)
		}
		wire := dev.WireEUI()
		c.add(hex.EncodeToString(wire), "[eui-"+short+"]")
		shown := slices.Clone(wire)
		slices.Reverse(shown)
		c.add(hex.EncodeToString(shown), "[eui-"+short+"]")
	}
	for i := range in.Zones {
		if z := &in.Zones[i]; !neutralName(z.Name) {
			c.add(z.Name, "room-"+strconv.Itoa(z.Number))
		}
	}
	// A short number would also match a temperature or a count.
	if home := strconv.FormatInt(int64(in.HomeID), 10); len(home) >= 5 {
		c.add(home, "[home]")
	}
	c.sort()
}

// clean returns the line without private data, or withheldLine.
func (c *logCleaner) clean(line string) string {
	line = strings.Join(strings.Fields(strings.ToValidUTF8(line, "?")), " ")
	line = c.replaceNames(line)
	lower := strings.ToLower(line)
	for _, p := range privatePatterns {
		if p.hints != nil && !slices.ContainsFunc(p.hints, func(h string) bool { return strings.Contains(lower, h) }) {
			continue
		}
		line = p.re.ReplaceAllLiteralString(line, p.with)
	}
	// These two are as rare as they are slow.
	if strings.Contains(line, " C (") {
		line = cleanSource(line)
	}
	if strings.Contains(line, "(id ") {
		line = cleanPreset(line)
	}
	if !known(line) {
		return withheldLine
	}
	return line
}

func cleanSource(line string) string {
	return tempSource.ReplaceAllStringFunc(line, func(m string) string {
		s := tempSource.FindStringSubmatch(m)
		if s[1] == "" || shortID.MatchString(s[1]) || placeholder.MatchString(s[1]) || neutralName(s[1]) {
			return m
		}
		return " C ([name])" + s[2]
	})
}

func cleanPreset(line string) string {
	return presetName.ReplaceAllStringFunc(line, func(m string) string {
		s := presetName.FindStringSubmatch(m)
		if neutralName(s[1]) {
			return m
		}
		return `"[name]"` + s[2]
	})
}

// replaceNames replaces each known value that stands as a whole word, so the
// name "Jo" leaves the word "job" alone.
func (c *logCleaner) replaceNames(line string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var b strings.Builder
	inWord := false
scan:
	for i := 0; i < len(line); {
		if !inWord {
			for _, name := range c.order {
				if !strings.HasPrefix(line[i:], name) {
					continue
				}
				end := i + len(name)
				last, _ := utf8.DecodeLastRuneInString(name)
				next, _ := utf8.DecodeRuneInString(line[end:])
				if end < len(line) && wordRune(last) && wordRune(next) {
					continue
				}
				b.WriteString(c.names[name])
				i = end
				inWord = wordRune(last)
				continue scan
			}
		}
		r, n := utf8.DecodeRuneInString(line[i:])
		b.WriteString(line[i : i+n])
		inWord = wordRune(r)
		i += n
	}
	return b.String()
}
