package daemon

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"freedo/tado"
)

// Invented values. The EUI is in wire order.
const (
	cleanSerial = "VA0123456789"
	cleanWire   = "1aa0112233c51b00"
	cleanShown  = "001bc5332211a01a"
	cleanHome   = 1234567
	cleanToken  = "my-secret-token"
)

func cleanInstall() *tado.Install {
	return &tado.Install{HomeID: cleanHome,
		Devices: []tado.Device{{Kind: tado.KindValve, EUI: cleanWire, Serial: cleanSerial, Label: "Annas Zimmer"},
			{Kind: tado.KindValve, EUI: "2bb0112233c51b00", Serial: "VA0123456780", Label: "Heizkörper Wohnzimmer rechts"}},
		Zones: []tado.Zone{{Number: 1, Name: "Jo"}, {Number: 2, Name: "Wohnzimmer"}},
	}
}

func TestLogCleaner(t *testing.T) {
	c := newLogCleaner(cleanToken)
	in := cleanInstall()
	c.learn(in)
	short := in.Devices[0].Short()
	for _, tc := range []struct{ name, in, want string }{
		{"label", `csl follow: node=Annas Zimmer request=unavailable src=Annas Zimmer`, `csl follow: node=device-` + short + ` request=unavailable src=device-` + short},
		{"neutral label", `csl follow: node=Heizkörper Wohnzimmer rechts short=b02b`, `csl follow: node=Heizkörper Wohnzimmer rechts short=b02b`},
		{"whole words", `bridge: a job for Jo`, `bridge: a job for room-1`},
		{"serial", `device ` + cleanSerial + `: x`, `device serial-` + short + `: x`},
		{"unknown serial", `device RU9999999999: x`, `device [serial]: x`},
		{"path", `csl tx: reason="coap-ack 2.04 h/1234567/z/7/act d/` + cleanSerial + `/sen"`, `csl tx: reason="coap-ack 2.04 h/[home]/z/7/act d/serial-` + short + `/sen"`},
		{"other home", `csl tx: h/7654321/z/7`, `csl tx: h/[home]/z/7`},
		{"home id alone", `device x home 1234567 y`, `device x home [home] y`},
		{"euis", `csl ack node=? src=` + cleanWire + ` dst=` + cleanShown, `csl ack node=? src=[eui-` + short + `] dst=[eui-` + short + `]`},
		{"unknown eui and frame", `csl ack src=00112233c51b0099 head=69ec0f`, `csl ack src=[id] head=[frame]`},
		{"key", `bridge: key 000102030405060708090A0B0C0D0E0F`, `bridge: key [id]`},
		{"token", `bridge: ` + cleanToken, `bridge: [secret]`},
		{"address", `state: export served to 192.0.2.7:5123, Home Assistant user "anna"`, `state: export served to [address], Home Assistant user [user]`},
		{"ipv6", `state: export served to [2001:db8::7]:5123, with`, `state: export served to [address], with`},
		{"bare ipv6", `bridge: dial fe80::1:2 failed`, `bridge: dial [address] failed`},
		{"host", `bridge: the radio moves to tcp://annas-bridge.local:6638`, `bridge: the radio moves to [address]`},
		{"port", `radio: open /dev/serial/by-id/usb-1a86_X-if00: gone`, `radio: open [port]: gone`},
		{"plain port", `radio: open /dev/ttyUSB0: gone`, `radio: open /dev/ttyUSB0: gone`},
		{"file", `statistics: open /home/anna/x.db: denied`, `statistics: open [path]: denied`},
		{"sensor", `zone 1 owner: 20.50 C (Sensor Annas Bett) demand 5%`, `zone 1 owner: 20.50 C ([name]) demand 5%`},
		{"neutral sensor", `zone 1 owner: 20.50 C (device) demand 5%`, `zone 1 owner: 20.50 C (device) demand 5%`},
		{"preset", `WARNING: program presets: x, "Oma Erna" (id 3) takes over`, `WARNING: program presets: x, "[name]" (id 3) takes over`},
		{"foreign", `http: panic serving x`, withheldLine},
		{"time stays", `zone 6 heat-up 19.2 -> 20.0 C in 25m0s: 1.92 C/h`, `zone 6 heat-up 19.2 -> 20.0 C in 25m0s: 1.92 C/h`},
		{"tags stay", `zone 2 z/s from c03c: 6280=22.00 6240=00`, `zone 2 z/s from c03c: 6280=22.00 6240=00`},
		{"one line", "bridge: a\nb", `bridge: a b`},
	} {
		got := c.clean(tc.in)
		if got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
		if again := c.clean(got); got != withheldLine && again != got {
			t.Errorf("%s: a second pass changes the line: %s", tc.name, again)
		}
	}
	// A renamed device keeps its old name out of the log.
	in = cleanInstall()
	in.Devices[0].Label = "Bad"
	c.learn(in)
	if got := c.clean("csl tx: node=Annas Zimmer"); strings.Contains(got, "Anna") {
		t.Errorf("the old name stays: %s", got)
	}
}

func TestNeutralName(t *testing.T) {
	for name, want := range map[string]bool{
		"Wohnzimmer": true, "Küche": true, "Bath 2": true, "Living room": true, "Heizung WC": true, "Room A": false, "": true,
		"Annas Zimmer": false, "Zimmer von Max": false, "Anna": false, "Bad 01711234567": false, "chambre d'ami": true, "chambre d'Anna": false,
	} {
		if got := neutralName(name); got != want {
			t.Errorf("neutralName(%q) = %v, want %v", name, got, want)
		}
	}
}

// Every log call of the daemon has a form that knownLine covers. A new form is
// left out of a report until somebody has read it for private data.
func TestEveryLogLineIsKnown(t *testing.T) {
	verb := regexp.MustCompile(`%[-+# 0]*[\d.]*[a-zA-Z]`)
	calls := 0
	for _, root := range []string{"../../internal", "../../tado", "../../cc1101"} {
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Printf" {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "log" {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok {
					return true
				}
				format, _ := strconv.Unquote(lit.Value)
				calls++
				// These carry the name of a radio path or of a kind of row, such as "rx autoack".
				if strings.HasPrefix(format, "%s: %v") || strings.HasPrefix(format, "%s %d: ") {
					return true
				}
				line := verb.ReplaceAllStringFunc(format, func(v string) string {
					if strings.HasSuffix(v, "q") {
						return `"x"`
					}
					return "x"
				})
				line = strings.ReplaceAll(line, "PUT x", "PUT d/x")
				if !known(line) {
					t.Errorf("%s: a report leaves out the line %q: see knownLine", path, format)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls < 100 {
		t.Errorf("found %d log calls: the test reads the wrong folders", calls)
	}
}

func newTestJournal(t *testing.T) *logJournal {
	t.Helper()
	c := newLogCleaner()
	c.learn(cleanInstall())
	j := openJournal(filepath.Join(t.TempDir(), journalFile), c, io.Discard)
	if j == nil {
		t.Fatal("no journal")
	}
	t.Cleanup(j.close)
	return j
}

func TestLogJournalStoresCleanLines(t *testing.T) {
	j := newTestJournal(t)
	l := log.New(j, "", log.LstdFlags)
	l.Printf("zone 1 queued rewrite for Annas Zimmer")
	l.Printf("something else about Anna")
	j.note("freedo: stops: terminated")
	j.close()
	raw, err := os.ReadFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Anna") {
		t.Errorf("the file holds a name: %s", raw)
	}
	lines, withheld, err := j.between(time.Now().Add(-time.Hour), time.Now())
	if err != nil || len(lines) != 2 || withheld != 1 || !strings.HasSuffix(lines[1], "freedo: stops: terminated") {
		t.Errorf("between = %q, %d, %v", lines, withheld, err)
	}
	if lines, _, _ := j.between(time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)); len(lines) != 0 {
		t.Errorf("lines before the period: %q", lines)
	}
	if info, _ := os.Stat(j.path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
}

func TestLogJournalIsBounded(t *testing.T) {
	c := newLogCleaner()
	j := &logJournal{path: filepath.Join(t.TempDir(), journalFile), segment: 1000, cleaner: c}
	if err := j.open(); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Format(journalStamp)
	for i := range 500 {
		j.append(stamp + " bridge: line " + strconv.Itoa(i))
	}
	defer j.f.Close()
	files, _ := filepath.Glob(j.path + "*")
	var total int64
	for _, f := range files {
		info, _ := os.Stat(f)
		total += info.Size()
	}
	if len(files) != journalSegments || total > journalSegments*1100 {
		t.Errorf("%d files, %d bytes", len(files), total)
	}
	lines, _, err := j.between(time.Now().Add(-time.Hour), time.Now())
	if at := j.oldest.Load(); at == 0 {
		t.Error("the journal does not know its oldest line")
	}
	if err != nil || len(lines) == 0 || !strings.HasSuffix(lines[len(lines)-1], " 499") {
		t.Errorf("the newest line is not the last: %v, %d lines", err, len(lines))
	}
}

// A disk that does not take a line must not stop the log call of the engine.
func TestLogJournalNeverBlocks(t *testing.T) {
	j := &logJournal{cleaner: newLogCleaner(), queue: make(chan string, 1)}
	for range 3 {
		if _, err := j.Write([]byte(time.Now().Format(journalStamp) + " bridge: x\n")); err != nil {
			t.Fatal(err)
		}
	}
	if got := j.lost.Load(); got != 2 {
		t.Errorf("lost = %d, want 2", got)
	}
	var warn bytes.Buffer
	if j := openJournal(filepath.Join(t.TempDir(), "absent", "x"), newLogCleaner(), &warn); j != nil || warn.Len() == 0 {
		t.Error("a file that cannot be opened gives no warning")
	}
	var none *logJournal
	none.note("x")
	none.learn(nil)
	none.close()
}

func TestLogExport(t *testing.T) {
	a := newInstallAPI(t)
	h := a.d.mux()
	get := func(q string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/log/export"+q, nil))
		return rec
	}
	if got := get("").Code; got != http.StatusConflict {
		t.Errorf("without a journal: %d, want 409", got)
	}
	a.d.journal = newTestJournal(t)
	in := a.d.inst.Load()
	a.d.journal.learn(in)
	for i := range in.Devices {
		a.d.journal.note("device %s (%s) %s: x", in.Devices[i].Serial, in.Devices[i].Label, in.Devices[i].EUI)
	}
	a.d.journal.close()
	rec := get("")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(body, "freedo version: ") || !strings.Contains(body, "\nLogs: ") {
		t.Fatalf("export: %d %s", rec.Code, body)
	}
	for i := range in.Devices {
		for _, private := range []string{in.Devices[i].Serial, in.Devices[i].EUI} {
			if private != "" && strings.Contains(body, private) {
				t.Errorf("the export holds %s", private)
			}
		}
	}
	if strings.Contains(body, strconv.FormatUint(uint64(in.HomeID), 10)) {
		t.Error("the export holds the home id")
	}
	for _, q := range []string{"?from=x", "?to=yesterday", "?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z", "?zones=x", "?zones=999", "?names=x"} {
		if got := get(q).Code; got != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, got)
		}
	}
}

func TestZoneFilter(t *testing.T) {
	in := cleanInstall()
	// Invented devices: two in zone 2, one in zone 1. The last one has no room.
	in.Devices = append(in.Devices, tado.Device{Kind: tado.KindValve, EUI: "3cc0112233c51b00", Label: "Heizkörper Wohnzimmer"},
		tado.Device{Kind: tado.KindValve, EUI: "4dd0112233c51b00", Label: "Heizung Flur"})
	in.Zones[0].Members = []string{cleanWire}
	in.Zones[1].Members = []string{"2bb0112233c51b00", "3cc0112233c51b00"}
	one, two := in.Devices[0].Short(), in.Devices[1].Short()
	f := newZoneFilter(in)
	for _, tc := range []struct {
		line string
		keep bool
	}{
		{"zone 2 queued rewrite", true},
		{"zone 1 queued rewrite", false},
		{"zone 22 queued rewrite", false},
		{"zones [1 2]: the release waits", true},
		{"zones [1 3]: the release waits", false},
		{"freedo: stops: terminated", true},
		{"rx autoack: serial link fault", true},
		{"csl follow: node=Heizkörper Wohnzimmer rechts request=unavailable", true},
		{"csl follow: node=Heizkörper Wohnzimmer request=unavailable", true},
		{"csl follow: node=device-" + one + " request=unavailable", false},
		{"csl tx: node=? short=" + one + " queue=false", false},
		{"csl tx: node=? short=" + two + " queue=false", true},
		{"csl follow: node=An old name request=unavailable", true},
		{"csl follow: node=Heizung Flur request=unavailable", true},
		{"csl tx: reason=\"coap-ack 2.04 h/[home]/z/1/act\" mid=" + two, false},
		{"bridge: answer mid=" + one, true},
		{"csl tx: node=Heizkörper Wohnzimmer reason=\"device-" + one + "->Heizkörper Wohnzimmer\"", true},
		{"daemon: 10 devices, 8 zones", true},
	} {
		if got := len(f.keep([]string{tc.line}, []int{2})) == 1; got != tc.keep {
			t.Errorf("%q: kept = %v, want %v", tc.line, got, tc.keep)
		}
	}
}

func TestLogExportPeriodAndZones(t *testing.T) {
	a := newInstallAPI(t)
	a.d.journal = newTestJournal(t)
	a.d.inst.Store(cleanInstall())
	zone := 1
	at := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	for i, text := range []string{"before", "first", "last", "after"} {
		a.d.journal.put(at.Add(time.Duration(i)*time.Minute).Format(journalStamp) + " zone " + strconv.Itoa(zone) + " " + text)
	}
	a.d.journal.put(at.Add(90*time.Second).Format(journalStamp) + " zone 9999 other")
	a.d.journal.close()
	q := url.Values{"from": {at.Add(time.Minute).UTC().Format(time.RFC3339)}, "to": {at.Add(2 * time.Minute).UTC().Format(time.RFC3339)}, "zones": {strconv.Itoa(zone)}}
	rec := httptest.NewRecorder()
	a.d.mux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/log/export?"+q.Encode(), nil))
	body := rec.Body.String()
	for text, want := range map[string]bool{" before": false, " first": true, " last": true, " after": false, "9999": false, "1 lines of other rooms left out": true} {
		if strings.Contains(body, text) != want {
			t.Errorf("the export holds %q: want %v\n%s", text, want, body)
		}
	}
	if health, _ := a.d.healthBase(); health["logSinceUnix"] != at.Unix() {
		t.Errorf("logSinceUnix = %v, want %d", health["logSinceUnix"], at.Unix())
	}
}

func TestLogExportHidesNames(t *testing.T) {
	a := newInstallAPI(t)
	in := cleanInstall()
	in.Zones[1].Members = []string{"2bb0112233c51b00"}
	a.d.inst.Store(in)
	a.d.journal = newTestJournal(t)
	a.d.journal.note("csl follow: node=Heizkörper Wohnzimmer rechts request=x")
	a.d.journal.close()
	get := func(q string) string {
		rec := httptest.NewRecorder()
		a.d.mux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/log/export"+q, nil))
		return rec.Body.String()
	}
	if body := get(""); strings.Count(body, "Wohnzimmer") != 2 {
		t.Errorf("a neutral name is gone without the option:\n%s", body)
	}
	body := get("?names=hide&zones=2")
	if strings.Contains(body, "Wohnzimmer") || !strings.Contains(body, `zone 2 "room-2"`) ||
		!strings.Contains(body, "node=device-"+in.Devices[1].Short()+" request") {
		t.Errorf("the option leaves a name or drops the line:\n%s", body)
	}
}

func BenchmarkLogCleaner(b *testing.B) {
	c := newLogCleaner(cleanToken)
	c.learn(cleanInstall())
	line := `csl tx: node=Annas Zimmer short=b02b queue=false bootstrap=false sent=26 ack=true follow=0 dropped=0 reason="coap-ack 2.04 d/` + cleanSerial + `/sen mid=5240" mid=-`
	for b.Loop() {
		c.clean(line)
	}
}
