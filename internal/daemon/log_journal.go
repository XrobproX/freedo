package daemon

// log_journal: a bounded copy of the daemon log on disk, and its export as a
// text that can be attached to a public issue. Docker and the Supervisor drop
// the log with the container, and a report needs the hours before a restart.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"freedo/internal/buildinfo"
	"freedo/tado"
)

const (
	journalFile = "freedo-log.txt"
	// A plant of ten devices writes about 3 MB a day, so the files hold five to six days.
	journalSegment  = 5 << 20
	journalSegments = 4
	journalQueue    = 2048
	journalStamp    = "2006/01/02 15:04:05"

	journalCloseBudget = 500 * time.Millisecond

	logExportPeriod = 24 * time.Hour
)

// logJournal takes the output of the standard logger. Write cleans the line and
// queues it, and one goroutine writes the file: a disk that is slow or full must
// not hold the engine, which logs while it answers the devices. A line that
// finds the queue full is dropped and counted.
type logJournal struct {
	path    string
	segment int64
	cleaner *logCleaner

	queue chan string
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
	lost  atomic.Uint64
	// oldest is the unix time of the first stored line, 0 with none.
	oldest atomic.Int64

	// mu orders the writes and the rotation against an export.
	mu   sync.Mutex
	f    *os.File
	size int64
}

// openJournal starts the journal at path. It warns and returns nil when the file
// cannot be opened: the daemon runs without it.
func openJournal(path string, cleaner *logCleaner, warn io.Writer) *logJournal {
	j := &logJournal{path: path, segment: journalSegment, cleaner: cleaner,
		queue: make(chan string, journalQueue), stop: make(chan struct{}), done: make(chan struct{})}
	if err := j.open(); err != nil {
		fmt.Fprintf(warn, "WARNING: the log file for a report is off: %v\n", err)
		return nil
	}
	go j.run()
	return j
}

func (j *logJournal) open() error {
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	j.f, j.size = f, info.Size()
	j.findOldest()
	return nil
}

// Write takes one entry of the standard logger, its time first. It never fails.
func (j *logJournal) Write(p []byte) (int, error) {
	entry := string(bytes.TrimSpace(p))
	if len(entry) <= len(journalStamp) {
		return len(p), nil
	}
	if _, err := time.Parse(journalStamp, entry[:len(journalStamp)]); err != nil {
		return len(p), nil
	}
	j.put(entry[:len(journalStamp)] + " " + j.cleaner.clean(entry[len(journalStamp):]))
	return len(p), nil
}

// note stores a line that is not in the log with a time, such as the start and the stop.
func (j *logJournal) note(format string, a ...any) {
	if j == nil {
		return
	}
	j.put(time.Now().Format(journalStamp) + " " + j.cleaner.clean(fmt.Sprintf(format, a...)))
}

// learn makes the cleaner know an installation before a line can name it.
func (j *logJournal) learn(in *tado.Install) {
	if j != nil {
		j.cleaner.learn(in)
	}
}

func (j *logJournal) put(line string) {
	select {
	case j.queue <- line:
	default:
		j.lost.Add(1)
	}
}

func (j *logJournal) run() {
	defer close(j.done)
	for {
		select {
		case line := <-j.queue:
			j.append(line)
		case <-j.stop:
			for {
				select {
				case line := <-j.queue:
					j.append(line)
				default:
					return
				}
			}
		}
	}
}

func (j *logJournal) append(line string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.size >= j.segment {
		j.rotate()
	}
	if j.f == nil && j.open() != nil {
		j.lost.Add(1)
		return
	}
	n, err := j.f.WriteString(line + "\n")
	j.size += int64(n)
	if err != nil {
		j.lost.Add(1)
	}
	if j.oldest.Load() == 0 {
		j.findOldest()
	}
}

// findOldest reads the time of the first line of the oldest file.
func (j *logJournal) findOldest() {
	for i := journalSegments - 1; i >= 0; i-- {
		f, err := os.Open(j.name(i))
		if err != nil {
			continue
		}
		stamp := make([]byte, len(journalStamp))
		_, err = io.ReadFull(f, stamp)
		f.Close()
		if err != nil {
			continue
		}
		if at, err := time.ParseInLocation(journalStamp, string(stamp), time.Local); err == nil {
			j.oldest.Store(at.Unix())
			return
		}
	}
	j.oldest.Store(0)
}

// rotate moves each file one place back and drops the oldest one.
func (j *logJournal) rotate() {
	if j.f != nil {
		j.f.Close()
		j.f = nil
	}
	j.size = 0
	for i := journalSegments - 1; i > 0; i-- {
		_ = os.Rename(j.name(i-1), j.name(i))
	}
	j.findOldest()
}

// name is the file of one segment. 0 is the one that takes the writes.
func (j *logJournal) name(i int) string {
	if i == 0 {
		return j.path
	}
	return j.path + "." + strconv.Itoa(i)
}

// close writes what is queued, for at most journalCloseBudget.
func (j *logJournal) close() {
	if j == nil {
		return
	}
	j.once.Do(func() { close(j.stop) })
	select {
	case <-j.done:
	case <-time.After(journalCloseBudget):
	}
}

// between returns the stored lines of a period, both ends included, and how many of
// them are withheld.
// The cleaner runs once more: a file of an older build can hold what a newer
// build removes.
func (j *logJournal) between(from, to time.Time) (lines []string, withheld int, err error) {
	stored, err := j.read(from, to)
	if err != nil {
		return nil, 0, err
	}
	for _, line := range stored {
		text := j.cleaner.clean(line[len(journalStamp):])
		if text == withheldLine {
			withheld++
			continue
		}
		lines = append(lines, line[:len(journalStamp)]+" "+text)
	}
	return lines, withheld, nil
}

// read returns the stored lines of a period, the oldest first.
func (j *logJournal) read(from, to time.Time) ([]string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var lines []string
	for i := journalSegments - 1; i >= 0; i-- {
		raw, err := os.ReadFile(j.name(i))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(raw)) {
			if len(line) <= len(journalStamp) {
				continue
			}
			at, err := time.ParseInLocation(journalStamp, line[:len(journalStamp)], time.Local)
			if err == nil && !at.Before(from) && !at.After(to) {
				lines = append(lines, line)
			}
		}
	}
	return lines, nil
}

// getLogExport serves the cleaned log as one text. Its head follows the fields
// of the bug report template.
func (d *daemon) getLogExport(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	from, to, err := logPeriod(r, now)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in := d.inst.Load()
	hide, err := logHideNames(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	zones, err := logZones(r, in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if d.journal == nil {
		writeErr(w, http.StatusConflict, "this daemon keeps no log file")
		return
	}
	nodes, err := d.doReq(r, func(e *tado.EmuState) (any, error) { return d.nodeViews(e), nil })
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	lines, withheld, err := d.journal.between(from, to)
	if err != nil {
		// The error names the path of the file.
		writeErr(w, http.StatusInternalServerError, "the log file cannot be read")
		return
	}
	stored := len(lines)
	if len(zones) > 0 {
		lines = newZoneFilter(in).keep(lines, zones)
	}
	if hide && in != nil {
		// After the filter, which knows a device by its name.
		names := newNameHider(in)
		for i := range lines {
			lines[i] = names.replaceNames(lines[i])
		}
	}
	views, _ := nodes.([]tado.ValveView)
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="freedo-log-`+now.Format("20060102-1504")+`.txt"`)
	h.Set("Cache-Control", "no-store")
	out := bufio.NewWriter(w)
	defer out.Flush()
	d.writeLogHead(out, views, hide)
	fmt.Fprintf(out, "\nLogs: %s to %s, %d lines\n",
		from.Local().Format(journalStamp), to.Local().Format(journalStamp+" (UTC-07:00)"), len(lines))
	if len(zones) > 0 {
		fmt.Fprintf(out, "Only zones %s and the lines of no room: %d lines of other rooms left out\n", joinInts(zones), stored-len(lines))
	}
	if withheld > 0 {
		fmt.Fprintf(out, "%d lines of an unknown form left out\n", withheld)
	}
	if n := d.journal.lost.Load(); n > 0 {
		fmt.Fprintf(out, "%d lines not stored since the start\n", n)
	}
	out.WriteByte('\n')
	for _, line := range lines {
		out.WriteString(line)
		out.WriteByte('\n')
	}
}

func (d *daemon) writeLogHead(w io.Writer, views []tado.ValveView, hide bool) {
	banner := "none"
	if b := liveBanner.Load(); b != nil {
		banner = *b
	}
	fmt.Fprintf(w, "freedo version: %s\n", buildinfo.Version)
	fmt.Fprintf(w, "How you run freedo: %s\n", runsAs(d.mode))
	fmt.Fprintf(w, "Bridge firmware version: %s\n", banner)
	fmt.Fprintln(w, "\nDevices:")
	in := d.inst.Load()
	firmware := map[string]string{}
	for _, v := range views {
		for _, key := range []string{"fw_run_version", "fw_build_hash"} {
			if s := v.Telemetry[key]; s != "" {
				firmware[v.Short] = s
				break
			}
		}
	}
	if in != nil {
		for i := range in.Devices {
			dev := &in.Devices[i]
			fw := firmware[dev.Short()]
			if fw == "" {
				fw = "not reported"
			}
			fmt.Fprintf(w, "- %s %s, firmware %s\n", dev.Short(), dev.Kind, fw)
		}
		fmt.Fprintln(w, "\nRooms:")
		for i := range in.Zones {
			z := &in.Zones[i]
			name := z.Name
			if hide || !neutralName(name) {
				name = "room-" + strconv.Itoa(z.Number)
			}
			members, _ := in.ZoneMembers(z.Number)
			ids := make([]string, 0, len(members))
			for _, m := range members {
				ids = append(ids, m.Short())
			}
			if len(ids) == 0 {
				ids = append(ids, "no device")
			}
			fmt.Fprintf(w, "- zone %d %q: %s\n", z.Number, name, strings.Join(ids, ", "))
		}
	}
}

// logPeriod reads from and to. Without them the period is the last day.
func logPeriod(r *http.Request, now time.Time) (from, to time.Time, err error) {
	to = now
	if s := r.URL.Query().Get("to"); s != "" {
		if to, err = time.Parse(time.RFC3339, s); err != nil {
			return from, to, errors.New("to: want a time such as 2026-04-20T09:00:00Z")
		}
	}
	from = to.Add(-logExportPeriod)
	if s := r.URL.Query().Get("from"); s != "" {
		if from, err = time.Parse(time.RFC3339, s); err != nil {
			return from, to, errors.New("from: want a time such as 2026-04-20T09:00:00Z")
		}
	}
	if !from.Before(to) {
		return from, to, errors.New("from must be before to")
	}
	return from, to, nil
}

// logHideNames reads names. keep is the default, and hide replaces the neutral names too.
func logHideNames(r *http.Request) (bool, error) {
	switch s := r.URL.Query().Get("names"); s {
	case "", "keep":
		return false, nil
	case "hide":
		return true, nil
	}
	return false, errors.New("names: want keep or hide")
}

// logZones reads the zone numbers of zones, such as 2,5. None means every room.
func logZones(r *http.Request, in *tado.Install) ([]int, error) {
	s := r.URL.Query().Get("zones")
	if s == "" {
		return nil, nil
	}
	var zones []int
	for part := range strings.SplitSeq(s, ",") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, errors.New("zones: want zone numbers such as 2,5")
		}
		if in == nil {
			return nil, errNoInstall
		}
		if _, err := in.ZoneByNumber(n); err != nil {
			return nil, fmt.Errorf("zones: the installation has no zone %d", n)
		}
		zones = append(zones, n)
	}
	return zones, nil
}

func joinInts(list []int) string {
	out := make([]string, len(list))
	for i, n := range list {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}

// runsAs is the answer to "How you run freedo" of the bug report template.
func runsAs(mode string) string {
	if mode == "replay" {
		return "Replay or tests only"
	}
	if os.Getenv(supervisorTokenEnv) != "" {
		return "Home Assistant add-on"
	}
	for _, mark := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(mark); err == nil {
			return "Container"
		}
	}
	return "Built from source"
}
